"""
v8 → v9 upgrades of a chain shaped like mainnet before the Strategic Reserve burn
(ADR 008), and the failure cases the upgrade must survive without halting.

The chaintest entry of app.ReserveBurnSpecs is mainnet's scaled by 8e-8: 40 burns of
100 CRO (mainnet 1.25B CRO), one every 2s instead of every month, from a reserve that
vests 5,600 CRO (mainnet 70B) in 60 tranches with the remainder in the last one, as the
v5 handler split it.
"""

import json
from datetime import datetime, timedelta, timezone
from decimal import Decimal
from pathlib import Path

import pytest
import requests
from dateutil.parser import isoparse
from pystarport.cluster import SUPERVISOR_CONFIG_FILE
from pystarport.ports import api_port, rpc_port

from .test_upgrade import edit_chain_program, init_cosmovisor, upgrade
from .test_upgrade_v9 import (
    BURN_ADDRESS,
    RESERVE_ADDRESS,
    RESERVE_PER_BURN,
    RESERVE_PERIOD,
    RESERVE_TOTAL,
    assert_supply_after_burns,
    assert_v9_pre_upgrade_positions_lifecycle,
    setup_pre_v9_tier_positions,
)
from .tieredrewards_helpers import DENOM, claim_rewards
from .utils import (
    cluster_fixture,
    create_new_address,
    find_log_event_attrs,
    get_sync_info,
    module_address,
    wait_for_block,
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
REWARDS_POOL = module_address("rewards_pool")
POOL_FUNDING = 10_000_000_000
DELEGATION = 1_000_000_000_000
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
        post_init=_run_v8_binary,
        cmd=str(data / "cosmovisor/genesis/bin/chain-maind"),
    )


def _run_v8_binary(chain_id, data):
    """Start the nodes on the v8 binary itself rather than through cosmovisor;
    upgrade() repoints them at the v9 binary under the linked cosmovisor dir."""

    def prepare_node(i, _):
        (data / f"node{i}" / "cosmovisor").symlink_to("../../cosmovisor")
        return {
            "command": f"%(here)s/node{i}/cosmovisor/genesis/bin/chain-maind start "
            f"--home %(here)s/node{i}"
        }

    edit_chain_program(chain_id, data / SUPERVISOR_CONFIG_FILE, prepare_node)


def _upgrade_to_v9(cluster):
    return upgrade(cluster, "v9", summary="v9 zero minting and reserve burn")


def _get(cluster, path, height=None, node=0):
    headers = {"x-cosmos-block-height": str(height)} if height else {}
    rsp = requests.get(
        f"http://127.0.0.1:{api_port(cluster.base_port(node))}{path}",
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


def _block_unix(cluster, height):
    block = _get(cluster, f"/cosmos/base/tendermint/v1beta1/blocks/{height}")
    return int(isoparse(block["block"]["header"]["time"]).timestamp())


def _block_time(cluster):
    return isoparse(get_sync_info(cluster.status())["latest_block_time"])


def _committed_height(cluster):
    # The app may not have committed the latest CometBFT block yet.
    return cluster.block_height() - 1


def _tx(cluster, *args, gas=400000, from_=None):
    cli = cluster.cosmos_cli()
    rsp = json.loads(
        cli.raw(
            "tx",
            *args,
            "-y",
            from_=from_ or cluster.address("signer1"),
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
        shortfalls = [
            ev
            for ev in _events(
                cluster, int(r["height"]), SUPPLY_EVENT + "EventReserveBurnShortfall"
            )
            if int(ev["seq"]) == int(r["seq"])
        ]
        if burned == RESERVE_PER_BURN:
            assert not shortfalls, (r, shortfalls)
        else:
            assert [int(ev["burned"]) for ev in shortfalls] == [burned], (r, shortfalls)
    assert_supply_after_burns(cluster)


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


def _bonded(cluster, height):
    pool = _get(cluster, "/cosmos/staking/v1beta1/pool", height)["pool"]
    return int(pool["bonded_tokens"])


def _base_target(bonded):
    return int(Decimal(bonded) * TARGET_RATE / BLOCKS_PER_YEAR)


def _delegation_rewards(cluster, delegator, validator, height):
    path = f"/cosmos/distribution/v1beta1/delegators/{delegator}/rewards/{validator}"
    coins = _get(cluster, path, height)["rewards"]
    return sum(Decimal(c["amount"]) for c in coins if c["denom"] == DENOM)


def _assert_base_rewards_at_target(cluster, start, end):
    """In blocks without fees the top-up pays exactly bonded × 3% / blocks_per_year
    out of the rewards pool, and validators' outstanding rewards grow by exactly the
    top-ups: nothing mints. Returns the top-ups paid and the average stake."""
    params = _get(cluster, "/chainmain/tieredrewards/v1/params")["params"]
    assert Decimal(params["target_base_rewards_rate"]) == TARGET_RATE, params
    assert int(params["blocks_per_year"]) == BLOCKS_PER_YEAR, params

    paid, bonded_sum = 0, 0
    for h in range(start + 1, end + 1):
        # the BeginBlocker of h sees the stake committed at h - 1
        bonded = _bonded(cluster, h - 1)
        [ev] = _events(cluster, h, REWARDS_EVENT + "EventBaseRewardsTopUp")
        target = int(ev["target"]["amount"])
        assert target == _base_target(bonded), (h, bonded, ev)
        assert int(ev["fee_portion"]["amount"]) == 0, (h, ev)
        assert int(ev["top_up"]["amount"]) == target, (h, ev)
        paid += target
        bonded_sum += bonded
    pool_paid = _balance(cluster, REWARDS_POOL, start) - _balance(
        cluster, REWARDS_POOL, end
    )
    assert pool_paid == paid, (pool_paid, paid)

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
    return paid, Decimal(bonded_sum) / (end - start)


def _assert_top_up_fills_fees_to_target(cluster):
    """With fees below the target, the top-up pays only the difference, so stakers
    still get exactly the target."""
    rsp = cluster.transfer(
        cluster.address("signer1"),
        cluster.address("signer2"),
        f"1{DENOM}",
        fees=f"100000{DENOM}",
    )
    assert rsp["code"] == 0, rsp["raw_log"]
    h = int(rsp["height"]) + 1
    wait_for_fn("block after the fee", lambda: _committed_height(cluster) >= h)
    [ev] = _events(cluster, h, REWARDS_EVENT + "EventBaseRewardsTopUp")
    target, fee = int(ev["target"]["amount"]), int(ev["fee_portion"]["amount"])
    assert 0 < fee < target, ev
    # each part is truncated separately, so the sum can be one basecro short
    assert target - 1 <= int(ev["top_up"]["amount"]) + fee <= target, ev


def _assert_runway(cluster):
    h = _committed_height(cluster)
    rsp = _get(cluster, "/chainmain/tieredrewards/v1/rewards_pool_runway", h)
    pool = _balance(cluster, REWARDS_POOL, h)
    per_day = int(Decimal(_bonded(cluster, h)) * TARGET_RATE / 365)
    assert int(rsp["pool_balance"]["amount"]) == pool, rsp
    assert int(rsp["base_outflow_per_day"]) == per_day, rsp
    assert int(rsp["base_runway_days"]) == pool // per_day, rsp


def _assert_schedule(cluster, upgrade_height):
    """The schedule spreads the total over 40 burns, one per period from the upgrade
    block's time, each burn ran in the first block that reached its due time, and
    every slot is done."""
    status = _burn_status(cluster)
    cfg = status["config"]
    last_seq, period = int(cfg["last_seq"]), int(cfg["period_seconds"])
    assert int(cfg["first_seq"]) == 1 and last_seq == 40, cfg
    assert int(cfg["total_to_burn"]) == RESERVE_TOTAL, cfg
    assert int(cfg["amount_per_burn"]) * last_seq == RESERVE_TOTAL, cfg

    records = _burn_records(cluster)
    _assert_burned(cluster, records, [RESERVE_PER_BURN] * len(records))
    assert int(records[0]["height"]) == upgrade_height
    upgrade_time = int(records[0]["block_time"])
    for r in records:
        scheduled = int(r["scheduled_time"])
        assert scheduled == upgrade_time + (int(r["seq"]) - 1) * period, r
        # each burn runs in the first block whose time reaches its due time
        h = int(r["height"])
        assert _block_unix(cluster, h - 1) < scheduled <= int(r["block_time"]), r

    slots = status["schedule"]
    assert [int(s["seq"]) for s in slots] == list(range(1, last_seq + 1)), slots
    for s in slots:
        assert int(s["due_time"]) == upgrade_time + (int(s["seq"]) - 1) * period, s
        assert s["status"] == "BURN_SLOT_STATUS_DONE", s
    assert int(status["next_seq"]) == last_seq + 1, status
    assert int(status["remaining"]) == 0, status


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
    After v9:
    - the escrow holds exactly the total and the reserve keeps its vested coins;
    - the 40 burns are scheduled one per period from the upgrade block, all run on
      time, and the cap holds in every block;
    - base rewards pay 3% of the stake out of the rewards pool, fees included, and a
      plain delegator earns 3% and withdraws it;
    - the pre-upgrade tier position still claims its bonus, exits and withdraws.
    """
    cluster = v8_cluster
    _create_mainnet_like_reserve(cluster, tmp_path)
    _prefund(cluster, PREFUND)
    _send(cluster, REWARDS_POOL, POOL_FUNDING)
    tier_ctx = setup_pre_v9_tier_positions(cluster)
    validator = cluster.address("validator", i=0, bech="val")
    delegator = create_new_address(cluster, "plain-delegator")
    _send(cluster, delegator, DELEGATION + 1_000_000_000)
    _tx(
        cluster,
        "staking",
        "delegate",
        validator,
        f"{DELEGATION}{DENOM}",
        from_=delegator,
    )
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
    paid, bonded = _assert_base_rewards_at_target(cluster, start, end)
    # validator 0 charges no commission, so its delegators earn the full 3%
    earned = _delegation_rewards(
        cluster, delegator, validator, end
    ) - _delegation_rewards(cluster, delegator, validator, start)
    assert abs(earned / (paid * DELEGATION / bonded) - 1) < Decimal("0.0001"), earned
    rate = earned * BLOCKS_PER_YEAR / (DELEGATION * (end - start))
    assert abs(rate - TARGET_RATE) < Decimal("0.00001"), rate
    rsp = _tx(cluster, "distribution", "withdraw-rewards", validator, from_=delegator)
    withdrawn = find_log_event_attrs(rsp["events"], "withdraw_rewards")
    assert int(withdrawn["amount"].removesuffix(DENOM)) >= int(earned), withdrawn

    _assert_top_up_fills_fees_to_target(cluster)
    _assert_runway(cluster)

    rsp = claim_rewards(cluster, tier_ctx["owner"], tier_ctx["held"])
    assert rsp["code"] == 0, rsp["raw_log"]
    bonus = find_log_event_attrs(
        rsp["events"], REWARDS_EVENT + "EventBonusRewardsClaimed"
    )
    assert bonus and int(_parse(bonus["rewards"])[0]["amount"]) > 0, rsp["events"]
    assert_v9_pre_upgrade_positions_lifecycle(cluster, tier_ctx)

    _wait_for_burns(cluster, 40)
    _assert_schedule(cluster, height)
    _assert_cap_holds(cluster, height, _committed_height(cluster))


def _export_and_restart(cluster, tmp_path):
    """Stop the nodes, export node0's state and restart every node from it with an
    empty data dir. Returns the exported genesis."""
    cluster.supervisor.stopAllProcesses()
    exported = tmp_path / "exported-genesis.json"
    cli = cluster.cosmos_cli(0)
    cli.raw("export", home=cli.data_dir, output_document=str(exported))
    genesis = json.loads(exported.read_text())
    start = datetime.now(timezone.utc) + timedelta(seconds=5)
    genesis["genesis_time"] = start.isoformat().replace("+00:00", "Z")
    for i in range(cluster.nodes_len()):
        (cluster.home(i) / "config/genesis.json").write_text(json.dumps(genesis))
        cli = cluster.cosmos_cli(i)
        cli.raw("comet", "unsafe-reset-all", home=cli.data_dir)
    cluster.supervisor.startAllProcesses()
    wait_for_port(rpc_port(cluster.base_port(0)))
    wait_for_port(api_port(cluster.base_port(0)))
    wait_for_new_blocks(cluster, 1)
    return genesis


def test_v9_reserve_burn_survives_export(v8_cluster, tmp_path):
    """
    Export mid-schedule after v9 and restart every node from the exported genesis:
    - supply InitGenesis runs after bank and accepts escrow + total_burned ==
      prefunded + swept;
    - the burn configuration and records come back unchanged, the reserve stays a
      BaseAccount and the escrow a module account;
    - the remaining burns run on the original schedule and the cap still holds.
    """
    cluster = v8_cluster
    _create_mainnet_like_reserve(cluster, tmp_path)
    _prefund(cluster, PREFUND)
    _upgrade_to_v9(cluster)
    _wait_for_burns(cluster, 3)
    before = _burn_status(cluster)
    anchor = _get(cluster, "/chainmain/supply/v1/summary")["max_supply_anchor"]

    genesis = _export_and_restart(cluster, tmp_path)

    exported = genesis["app_state"]["supply"]
    next_seq = int(exported["next_burn_seq"])
    last_seq = int(before["config"]["last_seq"])
    assert 3 < next_seq <= last_seq, "the export must land mid-schedule"
    burned = (next_seq - 1) * RESERVE_PER_BURN
    assert int(exported["total_burned"]) == burned, exported
    assert exported["burn_config"] == before["config"], exported
    [escrow] = [
        b for b in genesis["app_state"]["bank"]["balances"] if b["address"] == ESCROW
    ]
    assert escrow["coins"] == [
        {"denom": DENOM, "amount": str(RESERVE_TOTAL - burned)}
    ], escrow

    first_height = int(genesis["initial_height"])
    assert cluster.block_height() >= first_height
    status = _burn_status(cluster)
    assert status["config"] == before["config"], status
    records = _burn_records(cluster)
    assert records[: next_seq - 1] == exported["burn_records"]
    reserve = _account(cluster, RESERVE_ADDRESS)
    assert reserve["@type"] == "/cosmos.auth.v1beta1.BaseAccount", reserve
    assert _balance(cluster, RESERVE_ADDRESS) == VESTED
    _assert_escrow_is_module_account(cluster)

    records = _wait_for_burns(cluster, next_seq + 1)
    resumed = records[next_seq - 1 :]
    assert [int(r["seq"]) for r in resumed] == [next_seq, next_seq + 1], resumed
    assert all(int(r["height"]) >= first_height for r in resumed), resumed
    assert all(int(r["burned_amount"]) == RESERVE_PER_BURN for r in resumed), resumed
    period = int(status["config"]["period_seconds"])
    start = int(records[0]["block_time"])
    for r in records:
        scheduled = int(r["scheduled_time"])
        assert scheduled == start + (int(r["seq"]) - 1) * period, r
        assert int(r["block_time"]) >= scheduled, r
    assert_supply_after_burns(cluster, first_height=first_height)

    # the first block after the restart can catch up every burn, and the height
    # before it does not exist on the re-imported chain
    s = _get(cluster, "/chainmain/supply/v1/summary", int(resumed[-1]["height"]))
    assert s["max_supply_anchor"] == anchor, s
    total_burned = int(s["total_reserve_burned"])
    assert int(s["max_supply"]) == int(anchor) - total_burned, s
    assert int(s["effective_supply"]) == int(s["max_supply"]), s
    assert int(s["reserve_escrow"]) + total_burned == RESERVE_TOTAL, s


def test_v9_reserve_burn_state_syncs(v8_cluster, tmp_path):
    """
    A new node state-syncs from a snapshot taken after v9, so the burn state reaches
    it only through snapshot restore:
    - its burn status, records, supply summary and reserve and escrow accounts match
      node0 at the same heights;
    - it applies the next burns itself and stays in step with node0.
    """
    cluster = v8_cluster
    _create_mainnet_like_reserve(cluster, tmp_path)
    _prefund(cluster, PREFUND)
    height = _upgrade_to_v9(cluster)
    # snapshots are taken every 5 blocks; the newest one must be after the upgrade
    wait_for_block(cluster, height + 6)

    i = cluster.create_node(moniker="statesync", statesync=True)
    cluster.supervisor.startProcess(f"{cluster.chain_id}-node{i}")
    wait_for_port(rpc_port(cluster.base_port(i)))
    wait_for_port(api_port(cluster.base_port(i)))

    def synced_info():
        return get_sync_info(cluster.cosmos_cli(i).status())

    def caught_up():
        try:
            info = synced_info()
        except Exception:  # the node refuses connections while it restores
            return False
        latest = int(info["latest_block_height"])
        return not info["catching_up"] and latest >= _committed_height(cluster)

    wait_for_fn("state sync", caught_up, timeout=180)
    restored = int(synced_info()["earliest_block_height"])
    assert restored > height, "the node must restore a post-upgrade snapshot"
    status = _get(cluster, "/chainmain/supply/v1/reserve_burn", node=i)
    next_seq = int(status["next_seq"])
    last_seq = int(status["config"]["last_seq"])
    assert next_seq + 2 <= last_seq, "burns must remain after the sync"

    def comparable(path, rsp):
        if path.endswith("/reserve_burn"):
            # DUE vs FUTURE is computed from the serving node's latest block time
            done = "BURN_SLOT_STATUS_DONE"
            rsp["schedule"] = [
                dict(s, status=s["status"] == done) for s in rsp["schedule"]
            ]
        return rsp

    def assert_same(h):
        for path in (
            "/chainmain/supply/v1/reserve_burn",
            "/chainmain/supply/v1/summary",
            f"/cosmos/auth/v1beta1/accounts/{RESERVE_ADDRESS}",
            f"/cosmos/auth/v1beta1/accounts/{ESCROW}",
            f"/cosmos/bank/v1beta1/balances/{RESERVE_ADDRESS}",
        ):
            synced = comparable(path, _get(cluster, path, h, node=i))
            assert synced == comparable(path, _get(cluster, path, h)), (h, path)

    assert_same(restored + 1)
    reserve = _get(cluster, f"/cosmos/auth/v1beta1/accounts/{RESERVE_ADDRESS}", node=i)
    assert reserve["account"]["@type"] == "/cosmos.auth.v1beta1.BaseAccount", reserve

    _wait_for_burns(cluster, next_seq + 1)
    wait_for_fn(
        "the synced node to apply two more burns",
        lambda: int(
            _get(cluster, "/chainmain/supply/v1/reserve_burn", node=i)["next_seq"]
        )
        > next_seq + 1,
        timeout=RESERVE_PERIOD * 2 + 60,
    )
    path = "/chainmain/supply/v1/reserve_burn/records"
    records = _get(cluster, path, node=i)["records"]
    assert records[: next_seq + 1] == _burn_records(cluster)[: next_seq + 1]
    for r in records[next_seq - 1 : next_seq + 1]:
        assert int(r["height"]) > restored, r
        assert int(r["burned_amount"]) == RESERVE_PER_BURN, r
        assert_same(int(r["height"]))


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
    wait_for_block(cluster, height + 6)
    last = _committed_height(cluster)
    _assert_cap_holds(cluster, height, last)

    for h in range(height + 1, last + 1):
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
