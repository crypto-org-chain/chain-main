"""
v8 → v9 upgrades of a chain shaped like mainnet before the Strategic Reserve burn
(ADR 008), and the failure cases the upgrade must survive without halting.

The chaintest entry of app.ReserveBurnSpecs is mainnet's scaled by 8e-8: 40 burns of
100 CRO (mainnet 1.25B CRO), one every 10s instead of every month, from a reserve that
vests 5,600 CRO (mainnet 70B) in 60 tranches with the remainder in the last one, as the
v5 handler split it.
"""

import json
import time
from datetime import timedelta
from decimal import Decimal
from pathlib import Path

import pytest
import requests
from dateutil.parser import isoparse
from pystarport.cluster import SUPERVISOR_CONFIG_FILE
from pystarport.ports import api_port, rpc_port

from .test_upgrade import edit_chain_program, init_cosmovisor, post_init, upgrade
from .test_upgrade_v9 import (
    RESERVE_ADDRESS,
    RESERVE_PER_BURN,
    RESERVE_PERIOD,
    RESERVE_TOTAL,
    assert_v9_pre_upgrade_positions_lifecycle,
    setup_pre_v9_tier_positions,
)
from .tieredrewards_helpers import DENOM, claim_rewards
from .utils import (
    cluster_fixture,
    find_log_event_attrs,
    get_sync_info,
    module_address,
    wait_for_fn,
    wait_for_new_blocks,
    wait_for_port,
)

pytestmark = pytest.mark.upgrade_reserve

CONFIG = Path(__file__).parent / "configs/upgrade-v9-reserve.jsonnet"

VESTING_TOTAL = 560_000_000_000
TRANCHES = 60
TRANCHE = VESTING_TOTAL // TRANCHES
LAST_TRANCHE = VESTING_TOTAL - TRANCHE * (TRANCHES - 1)
# Mainnet has vested 21 tranches when v9 lands on 2027-01-12; #22 vests four days later.
VESTED_TRANCHES = 21
VESTED = TRANCHE * VESTED_TRANCHES
LOCKED = VESTING_TOTAL - VESTED
PREFUND = RESERVE_TOTAL - LOCKED
VESTING_PERIOD = 86400

ESCROW = module_address("reserve_burn")
BURN_ADDRESS = "cro1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqtcgxmv"
REWARDS_POOL = module_address("rewards_pool")
POOL_FUNDING = 10_000_000_000
TARGET_RATE = Decimal("0.03")
BLOCKS_PER_YEAR = 6_311_520

SUPPLY_EVENT = "chainmain.supply.v1."
REWARDS_EVENT = "chainmain.tieredrewards.v1."


@pytest.fixture(scope="function")
def v8_cluster(worker_index, tmp_path_factory):
    data = tmp_path_factory.mktemp("data")
    init_cosmovisor(data, start="v8")
    yield from cluster_fixture(
        CONFIG,
        worker_index,
        data,
        post_init=post_init,
        cmd=str(data / "cosmovisor/genesis/bin/chain-maind"),
    )


def _run_v8(cluster):
    """Run the v8 binary directly; upgrade() repoints the nodes at v9."""
    edit_chain_program(
        cluster.chain_id,
        cluster.data_dir / SUPERVISOR_CONFIG_FILE,
        lambda i, _: {
            "command": f"%(here)s/node{i}/cosmovisor/genesis/bin/chain-maind start "
            f"--home %(here)s/node{i}"
        },
    )
    cluster.reload_supervisor()
    time.sleep(5)  # the old process can hold the port for a moment
    wait_for_port(rpc_port(cluster.config["validators"][0]["base_port"]))
    wait_for_new_blocks(cluster, 1)


def _upgrade_to_v9(cluster):
    return upgrade(cluster, "v9", summary="v9 zero minting and reserve burn")


def _get(cluster, path, height=None):
    headers = {"x-cosmos-block-height": str(height)} if height else {}
    rsp = requests.get(
        f"http://127.0.0.1:{api_port(cluster.base_port(0))}{path}",
        headers=headers,
        timeout=10,
    )
    rsp.raise_for_status()
    return rsp.json()


def _account(cluster, address):
    try:
        return _get(cluster, f"/cosmos/auth/v1beta1/accounts/{address}")["account"]
    except requests.HTTPError as exc:
        if exc.response.status_code == 404:
            return None
        raise


def _balance(cluster, address, height=None):
    path = f"/cosmos/bank/v1beta1/balances/{address}/by_denom?denom={DENOM}"
    return int(_get(cluster, path, height)["balance"]["amount"])


def _supply(cluster, height):
    path = f"/cosmos/bank/v1beta1/supply/by_denom?denom={DENOM}"
    return int(_get(cluster, path, height)["amount"]["amount"])


def _burn_status(cluster):
    return _get(cluster, "/chainmain/supply/v1/reserve_burn")


def _burn_records(cluster):
    return _get(cluster, "/chainmain/supply/v1/reserve_burn/records")["records"]


def _parse(value):
    try:
        return json.loads(value)
    except ValueError:
        return value


def _events(cluster, height, ev_type):
    """Attributes of the ev_type events in the begin/end block events of height."""
    url = f"http://127.0.0.1:{rpc_port(cluster.base_port(0))}/block_results"
    res = requests.get(url, params={"height": height}, timeout=10).json()["result"]
    return [
        {attr["key"]: _parse(attr["value"]) for attr in ev["attributes"]}
        for ev in res.get("finalize_block_events") or []
        if ev["type"] == ev_type
    ]


def _block_time(cluster):
    return isoparse(get_sync_info(cluster.status())["latest_block_time"])


def _committed_height(cluster):
    # The app may not have committed the latest CometBFT block yet.
    return cluster.block_height() - 1


def _tx(cluster, *args, gas=400000):
    cli = cluster.cosmos_cli()
    rsp = json.loads(
        cli.raw(
            "tx",
            *args,
            "-y",
            from_=cluster.address("signer1"),
            home=cli.data_dir,
            node=cli.node_rpc,
            keyring_backend="test",
            chain_id=cli.chain_id,
            output="json",
            gas=gas,
            fees=f"100000000{DENOM}",
        )
    )
    if rsp["code"] == 0:
        rsp = cli.event_query_tx_for(rsp["txhash"])
    assert rsp["code"] == 0, rsp["raw_log"]
    return rsp


def _send(cluster, to, amount):
    rsp = cluster.transfer(cluster.address("signer1"), to, f"{amount}{DENOM}")
    assert rsp["code"] == 0, rsp["raw_log"]


def _create_mainnet_like_reserve(cluster, tmp_path):
    """The reserve as v5 created it, half way through its 22nd period: 21 tranches
    vested and still held, 39 locked."""
    start = _block_time(cluster) - timedelta(
        seconds=VESTED_TRANCHES * VESTING_PERIOD + VESTING_PERIOD // 2
    )
    periods = [{"coins": f"{TRANCHE}{DENOM}", "length_seconds": VESTING_PERIOD}] * (
        TRANCHES - 1
    ) + [{"coins": f"{LAST_TRANCHE}{DENOM}", "length_seconds": VESTING_PERIOD}]
    periods_file = tmp_path / "reserve_periods.json"
    periods_file.write_text(
        json.dumps({"start_time": int(start.timestamp()), "periods": periods})
    )
    _tx(
        cluster,
        "vesting",
        "create-periodic-vesting-account",
        RESERVE_ADDRESS,
        str(periods_file),
        gas=2000000,
    )
    account = _account(cluster, RESERVE_ADDRESS)
    assert account["@type"] == "/cosmos.vesting.v1beta1.PeriodicVestingAccount", account
    assert _balance(cluster, RESERVE_ADDRESS) == VESTING_TOTAL


def _prefund(cluster, amount):
    """FinOps' plain send to the future escrow address, which creates a base account."""
    _send(cluster, ESCROW, amount)
    assert _balance(cluster, ESCROW) == amount
    assert _account(cluster, ESCROW)["@type"] == "/cosmos.auth.v1beta1.BaseAccount"


def _assert_escrowed(cluster, height, *, account_type, prefunded, swept):
    [ev] = _events(cluster, height, SUPPLY_EVENT + "EventReserveEscrowed")
    assert ev["reserve_account_type"] == account_type, ev
    assert int(ev["prefunded"]) == prefunded, ev
    assert int(ev["swept"]) == swept, ev
    assert int(ev["total_escrowed"]) == prefunded + swept, ev
    shortfall = max(0, RESERVE_TOTAL - prefunded - swept)
    assert int(ev["funding_shortfall"]) == shortfall, ev

    status = _burn_status(cluster)
    assert int(status["config"]["prefunded"]) == prefunded, status
    assert int(status["config"]["swept"]) == swept, status
    assert int(status["funding_shortfall"]) == shortfall, status
    return ev


def _assert_escrow_is_module_account(cluster):
    account = _account(cluster, ESCROW)
    assert account["@type"] == "/cosmos.auth.v1beta1.ModuleAccount", account
    assert account["name"] == "reserve_burn", account
    assert account["permissions"] == ["burner"], account


def _wait_for_burns(cluster, n):
    wait_for_fn(
        f"{n} reserve burns",
        lambda: int(_burn_status(cluster)["next_seq"]) > n,
        timeout=RESERVE_PERIOD * n + 60,
    )
    return _burn_records(cluster)[:n]


def _assert_burned(cluster, records, amounts):
    assert [int(r["seq"]) for r in records] == list(range(1, len(amounts) + 1))
    assert [int(r["burned_amount"]) for r in records] == amounts, records
    for r in records:
        burned = int(r["burned_amount"])
        shortfalls = _events(
            cluster, int(r["height"]), SUPPLY_EVENT + "EventReserveBurnShortfall"
        )
        if burned == RESERVE_PER_BURN:
            assert not shortfalls, (r, shortfalls)
        else:
            assert [int(ev["burned"]) for ev in shortfalls] == [burned], (r, shortfalls)


def _assert_cap_holds(cluster, upgrade_height, last_height):
    """Every block from the upgrade on: max supply = anchor − burned, effective supply
    equals it (nothing mints, nothing else burns), and bank supply falls only by the
    reserve burns. The anchor is the effective supply of the last v8 block."""
    before = upgrade_height - 1
    anchor = _supply(cluster, before) - _balance(cluster, BURN_ADDRESS, before)
    escrowed = int(_burn_status(cluster)["total_escrowed"])
    for h in range(upgrade_height, last_height + 1):
        s = _get(cluster, "/chainmain/supply/v1/summary", h)
        total, burned = int(s["total_supply"]), int(s["total_reserve_burned"])
        effective, max_supply = int(s["effective_supply"]), int(s["max_supply"])
        assert int(s["max_supply_anchor"]) == anchor, (h, s)
        assert max_supply == anchor - burned, (h, s)
        assert effective == total - int(s["burn_address_balance"]), (h, s)
        assert effective == max_supply and int(s["headroom"]) == 0, (h, s)
        assert int(s["reserve_escrow"]) + burned == escrowed, (h, s)


def _assert_base_rewards_at_target(cluster, start, end):
    """In blocks without fees the top-up pays exactly bonded × 3% / blocks_per_year,
    and validators' outstanding rewards grow by exactly the top-ups: nothing mints."""
    params = _get(cluster, "/chainmain/tieredrewards/v1/params")["params"]
    assert Decimal(params["target_base_rewards_rate"]) == TARGET_RATE, params
    assert int(params["blocks_per_year"]) == BLOCKS_PER_YEAR, params

    paid, bonded_sum = 0, 0
    for h in range(start + 1, end + 1):
        bonded = int(
            _get(cluster, "/cosmos/staking/v1beta1/pool", h - 1)["pool"][
                "bonded_tokens"
            ]
        )
        [ev] = _events(cluster, h, REWARDS_EVENT + "EventBaseRewardsTopUp")
        target = int(ev["target"]["amount"])
        assert target == int(Decimal(bonded) * TARGET_RATE / BLOCKS_PER_YEAR), (h, ev)
        assert int(ev["fee_portion"]["amount"]) == 0, (h, ev)
        assert int(ev["top_up"]["amount"]) == target, (h, ev)
        paid += target
        bonded_sum += bonded

    validators = _get(cluster, "/cosmos/staking/v1beta1/validators")["validators"]

    def outstanding(height):
        total = Decimal(0)
        for v in validators:
            path = (
                "/cosmos/distribution/v1beta1/validators/"
                f"{v['operator_address']}/outstanding_rewards"
            )
            for coin in _get(cluster, path, height)["rewards"]["rewards"]:
                if coin["denom"] == DENOM:
                    total += Decimal(coin["amount"])
        return total

    grown = outstanding(end) - outstanding(start)
    assert abs(grown - paid) < 1, (grown, paid)
    # yearly rate on the average stake of the window
    rate = grown * BLOCKS_PER_YEAR / bonded_sum
    assert abs(rate - TARGET_RATE) < Decimal("0.000001"), rate


def _quiet_window(cluster, blocks=10):
    """A range of blocks without transactions, once earlier fees are paid out."""
    wait_for_new_blocks(cluster, 2)
    start = _committed_height(cluster)
    wait_for_new_blocks(cluster, blocks)
    return start, _committed_height(cluster)


def test_v9_mainnet_like_reserve_burn(v8_cluster, tmp_path):
    """
    Happy path on a mainnet-shaped v8 chain:
    - the reserve is a periodic vesting account with 21 of 60 tranches vested;
    - FinOps prefunds total − locked to the escrow address with a plain send;
    - the rewards pool is funded and a tier position is open.
    After v9 the escrow holds exactly the total, the reserve keeps its vested coins,
    burns run from the upgrade block on, the cap holds every block, base rewards pay
    3% and the pre-upgrade position still claims and exits.
    """
    cluster = v8_cluster
    _run_v8(cluster)
    _create_mainnet_like_reserve(cluster, tmp_path)
    _prefund(cluster, PREFUND)
    _send(cluster, REWARDS_POOL, POOL_FUNDING)
    tier_ctx = setup_pre_v9_tier_positions(cluster)
    assert _account(cluster, module_address("mint")) is not None

    height = _upgrade_to_v9(cluster)

    ev = _assert_escrowed(
        cluster,
        height,
        account_type="*types.PeriodicVestingAccount",
        prefunded=PREFUND,
        swept=LOCKED,
    )
    assert int(ev["locked_at_upgrade"]) == LOCKED, ev
    assert int(ev["total_escrowed"]) == RESERVE_TOTAL, ev
    reserve = _account(cluster, RESERVE_ADDRESS)
    assert reserve["@type"] == "/cosmos.auth.v1beta1.BaseAccount", reserve
    assert _balance(cluster, RESERVE_ADDRESS) == VESTED
    _assert_escrow_is_module_account(cluster)
    assert _account(cluster, module_address("mint")) is None

    records = _wait_for_burns(cluster, 4)
    assert int(records[0]["height"]) == height, "burn #1 is due in the upgrade block"
    _assert_burned(cluster, records, [RESERVE_PER_BURN] * 4)
    status = _burn_status(cluster)
    assert int(status["escrow"]) + int(status["total_burned"]) == RESERVE_TOTAL
    assert int(status["funding_shortfall"]) == 0
    _assert_cap_holds(cluster, height, _committed_height(cluster))

    start, end = _quiet_window(cluster)
    _assert_base_rewards_at_target(cluster, start, end)

    rsp = claim_rewards(cluster, tier_ctx["owner"], tier_ctx["held"])
    assert rsp["code"] == 0, rsp["raw_log"]
    bonus = find_log_event_attrs(
        rsp["events"], REWARDS_EVENT + "EventBonusRewardsClaimed"
    )
    assert bonus and int(_parse(bonus["rewards"])[0]["amount"]) > 0, rsp["events"]
    assert_v9_pre_upgrade_positions_lifecycle(cluster, tier_ctx)

    # the chain kept burning through the position lifecycle without hitting the cap
    _wait_for_burns(cluster, int(_burn_status(cluster)["next_seq"]))
    _assert_cap_holds(cluster, height, _committed_height(cluster))


def test_v9_reserve_not_vesting_and_rewards_pool_empty(v8_cluster):
    """
    The reserve is no longer a vesting account when v9 lands, FinOps prefunds only the
    planned amount, and nobody funded the rewards pool:
    - nothing is swept and the reserve's spendable coins stay where they are;
    - the escrow runs out after three and a half burns: a partial burn, then zero
      burns, each with a shortfall event, and the chain keeps going;
    - base rewards report a shortfall instead of failing, and resume once the pool is
      refilled.
    """
    cluster = v8_cluster
    _run_v8(cluster)
    reserve_balance = 50_000_000_000
    _send(cluster, RESERVE_ADDRESS, reserve_balance)
    _prefund(cluster, PREFUND)

    height = _upgrade_to_v9(cluster)

    _assert_escrowed(
        cluster, height, account_type="*types.BaseAccount", prefunded=PREFUND, swept=0
    )
    assert _balance(cluster, RESERVE_ADDRESS) == reserve_balance
    _assert_escrow_is_module_account(cluster)

    full = PREFUND // RESERVE_PER_BURN
    records = _wait_for_burns(cluster, full + 2)
    _assert_burned(
        cluster,
        records,
        [RESERVE_PER_BURN] * full + [PREFUND - full * RESERVE_PER_BURN, 0],
    )
    assert _balance(cluster, ESCROW) == 0
    last = _committed_height(cluster)
    _assert_cap_holds(cluster, height, last)

    for h in range(last - 4, last + 1):
        [ev] = _events(cluster, h, REWARDS_EVENT + "EventBaseRewardsShortfall")
        assert int(ev["target"]["amount"]) > 0, (h, ev)
        assert int(ev["paid"]["amount"]) == 0, (h, ev)
        assert int(ev["pool_balance"]["amount"]) == 0, (h, ev)
        assert not _events(cluster, h, REWARDS_EVENT + "EventBaseRewardsTopUp")

    _send(cluster, REWARDS_POOL, POOL_FUNDING)
    start, end = _quiet_window(cluster, blocks=5)
    _assert_base_rewards_at_target(cluster, start, end)


def test_v9_reserve_missing_and_escrow_squatted(v8_cluster):
    """
    Nobody prefunds, there is no account at the reserve address, and someone created
    a delayed vesting account at the escrow address before the upgrade. The handler
    turns it into the escrow module account and its locked coins get burned: two full
    burns, a partial one, then zero burns, without halting.
    """
    cluster = v8_cluster
    _run_v8(cluster)
    squatted = 25_000_000_000
    end_time = int((_block_time(cluster) + timedelta(days=365)).timestamp())
    _tx(
        cluster,
        "vesting",
        "create-vesting-account",
        ESCROW,
        f"{squatted}{DENOM}",
        str(end_time),
        "--delayed",
    )
    account = _account(cluster, ESCROW)
    assert account["@type"] == "/cosmos.vesting.v1beta1.DelayedVestingAccount", account
    assert _account(cluster, RESERVE_ADDRESS) is None

    height = _upgrade_to_v9(cluster)

    _assert_escrowed(cluster, height, account_type="<nil>", prefunded=squatted, swept=0)
    _assert_escrow_is_module_account(cluster)
    assert _account(cluster, RESERVE_ADDRESS) is None

    full = squatted // RESERVE_PER_BURN
    records = _wait_for_burns(cluster, full + 2)
    _assert_burned(
        cluster,
        records,
        [RESERVE_PER_BURN] * full + [squatted - full * RESERVE_PER_BURN, 0],
    )
    assert _balance(cluster, ESCROW) == 0
    _assert_cap_holds(cluster, height, _committed_height(cluster))
