import enum
import hashlib
import json
import socket
import sys
import time
from datetime import timedelta
from decimal import Decimal

import bech32
from dateutil.parser import isoparse
from pystarport import cluster, expansion, ledger
from pystarport.ports import rpc_port
from pystarport.utils import format_doc_string

from .cosmoscli import ClusterCLI

#################
# CONSTANTS
# Response code
SUCCESS_CODE = 0

# Denomination
CRO_DENOM = "cro"
BASECRO_DENOM = "basecro"

# Command Line Options
GENERATE_ONLY = "--generate-only"

# Authorization Type
AUTHORIZATION_SEND = "send"
AUTHORIZATION_GENERIC = "generic"
AUTHORIZATION_DELEGATE = "delegate"
AUTHORIZATION_UNBOND = "unbond"
AUTHORIZATION_REDELEGATE = "redelegate"

# tx broadcasting mode
# Wait for the tx to pass/fail CheckTx
SYNC_BROADCASTING = "sync"
# (the default) Don't wait for pass/fail CheckTx; send and return tx immediately
ASYNC_BROADCASTING = "async"
# Wait for the tx to pass/fail CheckTx, DeliverTx, and be committed in a block
BLOCK_BROADCASTING = "block"

# Msg Type URL
SEND_MSG_TYPE_URL = "/cosmos.bank.v1beta1.MsgSend"
DELEGATE_MSG_TYPE_URL = "/cosmos.staking.v1beta1.MsgDelegate"
UNBOND_MSG_TYPE_URL = "/cosmos.staking.v1beta1.MsgUndelegate"
REDELEGATE_MSG_TYPE_URL = "/cosmos.staking.v1beta1.MsgBeginRedelegate"
WITHDRAW_DELEGATOR_REWARD_TYPE_URL = (
    "/cosmos.distribution.v1beta1.MsgWithdrawDelegatorReward"
)

# Module
STAKING = "staking"
AUTHZ = "authz"

# Querying commands for staking module
DELEGATION = "delegation"
DISTRIBUTION = "distribution"

# Querying commands for authz module
GRANTS = "grants"

# QUerying commands for distribution module
REWARDS = "rewards"


class ModuleAccount(enum.Enum):
    FeeCollector = "fee_collector"
    Mint = "mint"
    Gov = "gov"
    Distribution = "distribution"
    BondedPool = "bonded_tokens_pool"
    NotBondedPool = "not_bonded_tokens_pool"
    IBCTransfer = "transfer"
    RewardsPool = "rewards_pool"
    KeyRotationFeePool = "key_rotation_fee_pool"
    ReserveBurn = "reserve_burn"


@format_doc_string(
    options=",".join(v.value for v in ModuleAccount.__members__.values())
)
def module_address(name):
    """
    get address of module accounts

    :param name: name of module account, values: {options}
    """
    data = hashlib.sha256(ModuleAccount(name).value.encode()).digest()[:20]
    return bech32.bech32_encode("cro", bech32.convertbits(data, 8, 5))


def unwrap_account(rsp):
    """Flatten the amino-style account JSON returned by `cli.account(addr)`.

    The CLI returns either a flat proto-JSON dict (with `@type`) or an
    amino-wrapped one shaped like `{"type": ..., "value": {...}}`. Normalize
    to the proto shape so callers can read `acct["@type"]` uniformly.
    """
    if "@type" in rsp:
        return rsp
    if "account" in rsp:
        rsp = rsp["account"]
    if "@type" in rsp:
        return rsp
    if "type" in rsp and "value" in rsp:
        out = dict(rsp["value"])
        out["@type"] = rsp["type"]
        return out
    return rsp


def get_sync_info(s):
    return s.get("SyncInfo") or s.get("sync_info")


def wait_for_block(cli, height, timeout=240):
    for i in range(timeout * 2):
        try:
            status = cli.status()
        except AssertionError as e:
            print(f"get sync status failed: {e}", file=sys.stderr)
        else:
            current_height = int(get_sync_info(status)["latest_block_height"])
            if current_height >= height:
                break
            print("current block height", current_height)
        time.sleep(0.5)
    else:
        raise TimeoutError(f"wait for block {height} timeout")


def wait_for_new_blocks(cli, n, sleep=0.5):
    begin_height = int(get_sync_info((cli.status()))["latest_block_height"])
    while True:
        time.sleep(sleep)
        cur_height = int(get_sync_info((cli.status()))["latest_block_height"])
        if cur_height - begin_height >= n:
            break


def pay_fee(cli, payer, fee="100000000basecro"):
    """
    pay a transaction fee and wait for distribution to allocate it: since v9
    nothing mints, so fees are what pays delegators and the community pool
    """
    rsp = cli.transfer(payer, payer, "1basecro", fees=fee)
    assert rsp["code"] == 0, rsp["raw_log"]
    wait_for_new_blocks(cli, 2)


def wait_for_block_time(cli, t, timeout=120):
    print("wait for block time", t)
    deadline = time.perf_counter() + timeout
    while True:
        now = isoparse(get_sync_info(cli.status())["latest_block_time"])
        print("block time now:", now)
        if now >= t:
            break
        if time.perf_counter() > deadline:
            raise TimeoutError(
                f"timed out after {timeout}s waiting for block time {t} "
                f"(last seen: {now})"
            )
        time.sleep(0.5)


def wait_for_node_synced(cluster, i, timeout=240):
    def synced():
        try:
            return not get_sync_info(cluster.status(i))["catching_up"]
        except AssertionError as e:
            print(f"get sync status failed: {e}", file=sys.stderr)
            return False

    wait_for_fn(f"node{i} synced", synced, timeout=timeout)


def wait_for_port(port, host="127.0.0.1", timeout=40.0):
    start_time = time.perf_counter()
    while True:
        try:
            with socket.create_connection((host, port), timeout=timeout):
                break
        except OSError as ex:
            time.sleep(0.1)
            if time.perf_counter() - start_time >= timeout:
                raise TimeoutError(
                    "Waited too long for the port {} on host {} to start accepting "
                    "connections.".format(port, host)
                ) from ex


def cluster_fixture(
    config_path,
    worker_index,
    data,
    post_init=None,
    cmd=None,
):
    """
    init a single devnet
    """
    base_port = gen_base_port(worker_index)
    print("init cluster at", data, ", base port:", base_port)
    cluster.init_cluster(data, config_path, base_port, cmd=cmd)
    config = expansion.expand_jsonnet(config_path, None)
    clis = {}
    for key in config:
        if key == "relayer":
            continue

        chain_id = key
        chain_data = data / chain_id

        if post_init:
            post_init(chain_id, chain_data)

        clis[chain_id] = ClusterCLI(data, chain_id=chain_id, cmd=cmd)

    supervisord = cluster.start_cluster(data)

    try:
        for cli in clis.values():
            # wait for first node rpc port available before start testing
            wait_for_port(rpc_port(cli.config["validators"][0]["base_port"]))
            # wait for the first block generated before start testing
            wait_for_block(cli, 2)

        if len(clis) == 1:
            yield list(clis.values())[0]
        else:
            yield clis

    finally:
        supervisord.terminate()
        supervisord.wait()


def get_ledger():
    return ledger.Ledger()


def find_log_event_attrs(events, ev_type, cond=None):
    for ev in events:
        if ev["type"] == ev_type:
            attrs = {attr["key"]: attr["value"] for attr in ev["attributes"]}
            if cond is None or cond(attrs):
                return attrs
    return None


def get_proposal_id(rsp, msg="/cosmos.staking.v1beta1.MsgUpdateParams"):
    def cb(attrs):
        return "proposal_id" in attrs

    ev = find_log_event_attrs(rsp["events"], "submit_proposal", cb)
    # binaries before v9 prefix the message list with a comma
    assert ev["proposal_messages"].lstrip(",") == msg, rsp
    return ev["proposal_id"]


def approve_proposal(
    cluster,
    rsp,
    vote_option="yes",
    msg="/cosmos.staking.v1beta1.MsgUpdateParams",
    wait_tx=True,
    broadcast_mode="sync",
    expect_status=None,
    wait_voting_end=True,
):
    proposal_id = get_proposal_id(rsp, msg)
    proposal = cluster.query_proposal(proposal_id)
    proposal_status = proposal["status"]
    amount = cluster.balance(cluster.address("ecosystem"))
    if proposal_status == "PROPOSAL_STATUS_DEPOSIT_PERIOD" or (
        proposal_status == "PROPOSAL_STATUS_VOTING_PERIOD"
    ):
        top_up_wait_tx = wait_tx and proposal_status == "PROPOSAL_STATUS_DEPOSIT_PERIOD"
        total_deposit_before = sum(
            int(coin["amount"]) for coin in proposal.get("total_deposit", [])
        )
        rsp = cluster.gov_deposit(
            "ecosystem",
            proposal_id,
            "1cro",
            event_query_tx=top_up_wait_tx,
            broadcast_mode=broadcast_mode,
        )
        assert rsp["code"] == 0, rsp["raw_log"]

        if top_up_wait_tx:
            assert cluster.balance(cluster.address("ecosystem")) == amount - 100000000
        else:
            wait_for_fn(
                "governance deposit top-up",
                lambda: (
                    cluster.balance(cluster.address("ecosystem")) == amount - 100000000
                    and sum(
                        int(coin["amount"])
                        for coin in cluster.query_proposal(proposal_id).get(
                            "total_deposit", []
                        )
                    )
                    >= total_deposit_before + 100000000
                ),
                timeout=30,
                interval=0.5,
            )

        proposal = cluster.query_proposal(proposal_id)

    assert proposal["status"] == "PROPOSAL_STATUS_VOTING_PERIOD", proposal

    if vote_option is not None:
        voted_all = True
        for i in range(len(cluster.config["validators"])):
            # Some validator sets can make the outcome irreversible before every
            # validator has cast a vote. Stop once governance has finalized the
            # proposal instead of submitting votes against an inactive proposal.
            proposal = cluster.query_proposal(proposal_id)
            if proposal["status"] != "PROPOSAL_STATUS_VOTING_PERIOD":
                voted_all = False
                break

            rsp = cluster.cosmos_cli(i).gov_vote(
                "validator",
                proposal_id,
                vote_option,
                event_query_tx=wait_tx,
                broadcast_mode=broadcast_mode,
            )
            if rsp["code"] != 0:
                proposal = cluster.query_proposal(proposal_id)
                if (
                    "inactive proposal" in rsp["raw_log"]
                    and proposal["status"] != "PROPOSAL_STATUS_VOTING_PERIOD"
                ):
                    voted_all = False
                    break
                assert rsp["code"] == 0, rsp["raw_log"]

            proposal = cluster.query_proposal(proposal_id)
            if proposal["status"] != "PROPOSAL_STATUS_VOTING_PERIOD":
                voted_all = False
                break

        if voted_all:
            assert (
                int(cluster.query_tally(proposal_id, i=1)[vote_option + "_count"])
                == cluster.staking_pool()
            ), "all voted"
    else:
        assert cluster.query_tally(proposal_id) == {
            "yes_count": "0",
            "no_count": "0",
            "abstain_count": "0",
            "no_with_veto_count": "0",
        }

    print("proposal:", proposal)
    # Skipping the wait also skips the outcome checks, including expect_status.
    if not wait_voting_end:
        return amount

    wait_for_block_time(
        cluster, isoparse(proposal["voting_end_time"]) + timedelta(seconds=5)
    )
    proposal = cluster.query_proposal(proposal_id)
    if expect_status is not None:
        assert proposal["status"] == expect_status, proposal
    elif vote_option == "yes":
        assert proposal["status"] == "PROPOSAL_STATUS_PASSED", proposal
    else:
        assert proposal["status"] == "PROPOSAL_STATUS_REJECTED", proposal
    return amount


_next_unique = 0


def gen_base_port(worker_index):
    global _next_unique
    base_port = 10000 + (worker_index * 10 + _next_unique) * 100
    _next_unique += 1
    return base_port


def sign_single_tx_with_options(
    cli, tx_file, singer_name, *k_options, i=0, **kv_options
):
    return json.loads(
        cli.cosmos_cli(i).raw(
            "tx",
            "sign",
            tx_file,
            *k_options,
            from_=singer_name,
            home=cli.cosmos_cli(i).data_dir,
            keyring_backend="test",
            chain_id=cli.cosmos_cli(i).chain_id,
            node=cli.cosmos_cli(i).node_rpc,
            **kv_options,
        )
    )


def find_balance(balances, denom):
    "find a denom in the coin list, return the amount, if not exists, return 0"
    for balance in balances:
        if balance["denom"] == denom:
            return int(balance["amount"])
    return 0


def create_new_address(cluster, name="new-address"):
    cli = cluster.cosmos_cli()
    cli.raw(
        "keys",
        "add",
        name,
        keyring_backend="test",
        home=cli.data_dir,
        output="json",
    )
    return (
        cli.raw(
            "keys",
            "show",
            name,
            "-a",
            keyring_backend="test",
            home=cli.data_dir,
        )
        .decode()
        .strip()
    )


def create_permanent_lock_vesting_account(
    cluster, vested_amount, funder="signer1", name="permanent-locked-account"
):
    owner_addr = create_new_address(cluster, name)
    cli = cluster.cosmos_cli()

    rsp = cli.tx(
        "vesting",
        "create-permanent-locked-account",
        owner_addr,
        vested_amount,
        from_=cluster.address(funder),
        chain_id=cli.chain_id,
    )
    assert (
        rsp["code"] == 0
    ), f"create-permanent-locked-account failed: {rsp.get('raw_log', rsp)}"

    return owner_addr


def transfer(cli, from_, to, coins, *k_options, i=0, **kv_options):
    rsp = json.loads(
        cli.cosmos_cli(i).raw(
            "tx",
            "bank",
            "send",
            from_,
            to,
            coins,
            "-y",
            *k_options,
            home=cli.cosmos_cli(i).data_dir,
            keyring_backend="test",
            chain_id=cli.cosmos_cli(i).chain_id,
            node=cli.cosmos_cli(i).node_rpc,
            **kv_options,
        )
    )
    if GENERATE_ONLY not in k_options and rsp["code"] == 0:
        rsp = cli.cosmos_cli(i).event_query_tx_for(rsp["txhash"])
    return rsp


def grant_fee_allowance(cli, granter_address, grantee, *k_options, i=0, **kv_options):
    rsp = json.loads(
        cli.cosmos_cli(i).raw(
            "tx",
            "feegrant",
            "grant",
            granter_address,
            grantee,
            "-y",
            *k_options,
            home=cli.cosmos_cli(i).data_dir,
            keyring_backend="test",
            chain_id=cli.cosmos_cli(i).chain_id,
            node=cli.cosmos_cli(i).node_rpc,
            **kv_options,
        )
    )
    if rsp["code"] == 0:
        rsp = cli.cosmos_cli(i).event_query_tx_for(rsp["txhash"])
    return rsp


def revoke_fee_grant(cli, granter_address, grantee, *k_options, i=0, **kv_options):
    rsp = json.loads(
        cli.cosmos_cli(i).raw(
            "tx",
            "feegrant",
            "revoke",
            granter_address,
            grantee,
            "-y",
            *k_options,
            home=cli.cosmos_cli(i).data_dir,
            keyring_backend="test",
            chain_id=cli.cosmos_cli(i).chain_id,
            node=cli.cosmos_cli(i).node_rpc,
            **kv_options,
        )
    )
    if rsp["code"] == 0:
        rsp = cli.cosmos_cli(i).event_query_tx_for(rsp["txhash"])
    return rsp


def throw_error_for_non_success_code(func):
    def wrapper(*args, **kwargs):
        data = func(*args, **kwargs)
        # commands with --generate-only flag do not return response with code
        if "code" in data and data["code"] != SUCCESS_CODE:
            raise Exception(data)
        return data

    return wrapper


@throw_error_for_non_success_code
def exec_tx_by_grantee(cli, tx_file, grantee, *k_options, i=0, **kv_options):
    rsp = json.loads(
        cli.cosmos_cli(i).raw(
            "tx",
            "authz",
            "exec",
            tx_file,
            "-y",
            "--gas",
            "300000",
            *k_options,
            from_=grantee,
            home=cli.cosmos_cli(i).data_dir,
            **kv_options,
        )
    )
    if rsp["code"] == 0:
        rsp = cli.cosmos_cli(i).event_query_tx_for(rsp["txhash"])
    return rsp


@throw_error_for_non_success_code
def grant_authorization(
    cli, grantee, authorization_type, granter, *k_options, i=0, **kv_options
):
    rsp = json.loads(
        cli.cosmos_cli(i).raw(
            "tx",
            "authz",
            "grant",
            grantee,
            authorization_type,
            "-y",
            *k_options,
            from_=granter,
            home=cli.cosmos_cli(i).data_dir,
            **kv_options,
        )
    )
    if rsp["code"] == 0:
        rsp = cli.cosmos_cli(i).event_query_tx_for(rsp["txhash"])
    return rsp


@throw_error_for_non_success_code
def revoke_authorization(
    cli, grantee, msg_type, granter, *k_options, i=0, **kv_options
):
    rsp = json.loads(
        cli.cosmos_cli(i).raw(
            "tx",
            "authz",
            "revoke",
            grantee,
            msg_type,
            "-y",
            *k_options,
            from_=granter,
            home=cli.cosmos_cli(i).data_dir,
            **kv_options,
        )
    )
    if rsp["code"] == 0:
        rsp = cli.cosmos_cli(i).event_query_tx_for(rsp["txhash"])
    return rsp


def query_command(cli, *k_options, i=0, **kv_options):
    return json.loads(
        cli.cosmos_cli(i).raw(
            "query",
            *k_options,
            home=cli.cosmos_cli(i).data_dir,
            output="json",
            *kv_options,
        )
    )


def query_module_address(cluster, module_name):
    rsp = query_command(cluster, "auth", "module-account", module_name)
    return rsp["account"]["value"]["address"]


def query_delegations(cluster, delegator_addr):
    rsp = query_command(cluster, "staking", "delegations", delegator_addr)
    return rsp.get("delegation_responses") or []


def query_balances(cluster, addr):
    rsp = query_command(cluster, "bank", "balances", addr)
    return rsp.get("balances") or []


def query_staking_delegation(cluster, delegator_addr, validator_addr):
    rsp = query_command(
        cluster, "staking", "delegation", delegator_addr, validator_addr
    )
    return rsp["delegation_response"]


def query_block_info(cli, height, i=0):
    return json.loads(
        cli.cosmos_cli(i).raw(
            "query",
            "block",
            height,
            type="height",
            home=cli.cosmos_cli(i).data_dir,
        )
    )


@throw_error_for_non_success_code
def delegate_amount(
    cli, validator_address, amount, from_, *k_options, i=0, **kv_options
):
    rsp = json.loads(
        cli.cosmos_cli(i).raw(
            "tx",
            "staking",
            "delegate",
            validator_address,
            amount,
            "-y",
            *k_options,
            from_=from_,
            home=cli.cosmos_cli(i).data_dir,
            **kv_options,
        )
    )
    if GENERATE_ONLY not in k_options and rsp["code"] == 0:
        rsp = cli.cosmos_cli(i).event_query_tx_for(rsp["txhash"])
    return rsp


@throw_error_for_non_success_code
def unbond_amount(cli, validator_address, amount, from_, *k_options, i=0, **kv_options):
    rsp = json.loads(
        cli.cosmos_cli(i).raw(
            "tx",
            "staking",
            "unbond",
            validator_address,
            amount,
            "-y",
            *k_options,
            from_=from_,
            home=cli.cosmos_cli(i).data_dir,
            **kv_options,
        )
    )
    if GENERATE_ONLY not in k_options and rsp["code"] == 0:
        rsp = cli.cosmos_cli(i).event_query_tx_for(rsp["txhash"])
    return rsp


@throw_error_for_non_success_code
def redelegate_amount(
    cli, src_validator, dst_validator, amount, from_, *k_options, i=0, **kv_options
):
    rsp = json.loads(
        cli.cosmos_cli(i).raw(
            "tx",
            "staking",
            "redelegate",
            src_validator,
            dst_validator,
            amount,
            "-y",
            *k_options,
            from_=from_,
            home=cli.cosmos_cli(i).data_dir,
            **kv_options,
        )
    )
    if GENERATE_ONLY not in k_options and rsp["code"] == 0:
        rsp = cli.cosmos_cli(i).event_query_tx_for(rsp["txhash"])
    return rsp


def query_delegation_amount(cluster, delegator_address, validator_address):
    try:
        delegation_amount = query_command(
            cluster, STAKING, DELEGATION, delegator_address, validator_address
        )
    except AssertionError:
        return {"denom": BASECRO_DENOM, "amount": "0"}
    return delegation_amount["delegation_response"]["balance"]


def query_total_reward_amount(cluster, delegator_address, validator_address=""):
    try:
        rewards = query_command(
            cluster, DISTRIBUTION, REWARDS, delegator_address, validator_address
        )
    except AssertionError:
        return 0

    if validator_address:
        total_reward = sum(float(r["amount"]) for r in rewards["rewards"])
    else:
        total_reward = (
            sum([float(r["amount"]) for r in rewards["total"]])
            if rewards["total"]
            else 0
        )

    return total_reward


@throw_error_for_non_success_code
def withdraw_all_rewards(cli, from_delegator, *k_options, i=0, **kv_options):
    rsp = json.loads(
        cli.cosmos_cli(i).raw(
            "tx",
            "distribution",
            "withdraw-all-rewards",
            "-y",
            *k_options,
            from_=from_delegator,
            home=cli.cosmos_cli(i).data_dir,
            **kv_options,
        )
    )
    if GENERATE_ONLY not in k_options and rsp["code"] == 0:
        rsp = cli.cosmos_cli(i).event_query_tx_for(rsp["txhash"])
    return rsp


def wait_for_fn(name, fn, *, timeout=240, interval=1):
    for i in range(int(timeout / interval)):
        result = fn()
        if result:
            return result
        time.sleep(interval)
    else:
        raise TimeoutError(f"wait for {name} timeout")


def get_default_expedited_params(gov_param, is_legacy=False):
    default_min_expedited_deposit_token_ratio = 5
    default_threshold_ratio = 1.334
    default_period_ratio = 0.5
    if is_legacy:
        min_deposit = gov_param["deposit_params"]["min_deposit"][0]
        voting_period = gov_param["voting_params"]["voting_period"]
        voting_period = f"{int(int(voting_period) / 1e9)}s"
        threshold = gov_param["tally_params"]["threshold"]
    else:
        min_deposit = gov_param["min_deposit"][0]
        voting_period = gov_param["voting_period"]
        threshold = gov_param["threshold"]

    expedited_threshold = float(threshold) * default_threshold_ratio
    expedited_threshold = Decimal(f"{expedited_threshold}")
    expedited_voting_period = int(int(voting_period[:-1]) * default_period_ratio)

    min_deposit_amount = int(min_deposit["amount"])
    expedited_amount = min_deposit_amount * default_min_expedited_deposit_token_ratio

    return {
        "expedited_min_deposit": [
            {
                "denom": min_deposit["denom"],
                "amount": str(expedited_amount),
            }
        ],
        "expedited_threshold": f"{expedited_threshold:.18f}",
        "expedited_voting_period": f"{expedited_voting_period}s",
    }


def assert_expedited_gov_params(cli, old_param, is_legacy=False):
    param = cli.query_params("gov")
    expedited_param = get_default_expedited_params(old_param, is_legacy)
    for key, value in expedited_param.items():
        assert param[key] == value, param


def assert_v6_circuit_is_working(cli, cluster):
    # verify upgrade handler has added super admin accounts
    rsp = json.loads(
        cli.raw(
            "query",
            "circuit",
            "accounts",
            home=cli.data_dir,
            node=cli.node_rpc,
            output="json",
        )
    )
    assert rsp["accounts"] == [
        {
            "address": "cro1sjcrmp0ngft2n2r3r4gcva4llfj8vjdnefdg4m",
            "permissions": {
                "level": "LEVEL_SUPER_ADMIN",
            },
        },
        {
            "address": "cro1jgt29q28ehyc6p0fd5wqhwswfxv59lhppz3v65",
            "permissions": {
                "level": "LEVEL_SUPER_ADMIN",
            },
        },
    ], "x/circuit super admin accounts should be added during upgrade" + str(
        rsp["accounts"]
    )

    community_addr = cluster.address("community")
    ecosystem_addr = cluster.address("ecosystem")
    signer1_addr = cluster.address("signer1")
    signer2_addr = cluster.address("signer2")

    # use unauthorized account to disable MsgSend should fail
    rsp = cli.tx(
        "circuit",
        "disable",
        "/cosmos.bank.v1beta1.MsgSend",
        from_=signer1_addr,
        broadcast_mode="sync",
        output="json",
        wait_tx=True,
    )
    assert (
        rsp["code"] != 0
    ), "x/circuit unauthorized account should not be able to disable message"

    # use unauthorized account to authorize another account should fail
    rsp = cli.tx(
        "circuit",
        "authorize",
        community_addr,
        "'{\"level\":3}'",
        from_=signer1_addr,
        broadcast_mode="sync",
        output="json",
        wait_tx=True,
    )
    assert (
        rsp["code"] != 0
    ), "x/circuit non-super-admin account should not be able to authorize others"

    # use super admin account to authorize any account should work
    rsp = cli.tx(
        "circuit",
        "authorize",
        signer1_addr,
        "'{\"level\":3}'",
        from_=ecosystem_addr,
        broadcast_mode="sync",
        output="json",
        wait_tx=True,
    )
    assert rsp["code"] == 0, (
        "x/circuit super admin account should be able to authorize signer1: "
        + rsp["raw_log"]
    )

    rsp = json.loads(
        cli.raw(
            "query",
            "circuit",
            "accounts",
            home=cli.data_dir,
            node=cli.node_rpc,
            output="json",
        )
    )
    assert rsp["accounts"] == [
        {
            "address": signer1_addr,
            "permissions": {
                "level": "LEVEL_SUPER_ADMIN",
            },
        },
        {
            "address": "cro1sjcrmp0ngft2n2r3r4gcva4llfj8vjdnefdg4m",
            "permissions": {
                "level": "LEVEL_SUPER_ADMIN",
            },
        },
        {
            "address": "cro1jgt29q28ehyc6p0fd5wqhwswfxv59lhppz3v65",
            "permissions": {
                "level": "LEVEL_SUPER_ADMIN",
            },
        },
    ], "x/circuit newly authorized account should be in the accounts list: " + str(
        rsp["accounts"]
    )

    # use newly authorized account to disable MsgSend should work
    rsp = cli.tx(
        "circuit",
        "disable",
        "/cosmos.bank.v1beta1.MsgSend",
        from_=signer1_addr,
        broadcast_mode="sync",
        output="json",
        wait_tx=True,
    )
    assert rsp["code"] == 0, (
        "x/circuit newly authorized account should be able to disable message: "
        + rsp["raw_log"]
    )
    rsp = json.loads(
        cli.raw(
            "query",
            "circuit",
            "disabled-list",
            home=cli.data_dir,
            node=cli.node_rpc,
            output="json",
        )
    )
    assert rsp["disabled_list"] == [
        "/cosmos.bank.v1beta1.MsgSend"
    ], "MsgBank should be in the x/circuit disabled list: " + str(rsp["disabled_list"])

    # use any account to send MsgSend should fail
    rsp = cli.transfer(
        signer2_addr,
        community_addr,
        "1basecro",
        wait_tx=False,
        broadcast_mode="sync",
    )
    assert (
        rsp["code"] != 0
    ), "transfer should fail when message is disabled in x/circuit"
    assert rsp["raw_log"] == "tx type not allowed"

    # re-enable MsgSend for cleanup
    rsp = cli.tx(
        "circuit",
        "reset",
        "/cosmos.bank.v1beta1.MsgSend",
        from_=ecosystem_addr,
        broadcast_mode="sync",
        output="json",
        wait_tx=True,
    )
    assert rsp["code"] == 0, (
        "x/circuit super admin account should be able to reset the disabled list: "
        + rsp["raw_log"]
    )
    rsp = json.loads(
        cli.raw(
            "query",
            "circuit",
            "disabled-list",
            home=cli.data_dir,
            node=cli.node_rpc,
            output="json",
        )
    )
    assert rsp == {}, "x/circuit disabled list should be empty after reset: " + str(rsp)

    # use any account to send MsgSend should work now
    rsp = cli.transfer(
        signer2_addr,
        community_addr,
        "1basecro",
        wait_tx=False,
        broadcast_mode="sync",
    )
    assert rsp["code"] == 0, (
        "transfer should work after message is re-enabled in x/circuit" + rsp["raw_log"]
    )

    # reset signer1's permissions back to LEVEL_NONE_UNSPECIFIED
    rsp = cli.tx(
        "circuit",
        "authorize",
        signer1_addr,
        "'{\"level\":0}'",
        from_=ecosystem_addr,
        broadcast_mode="sync",
        output="json",
        wait_tx=True,
    )
    assert rsp["code"] == 0, (
        "x/circuit super admin account should be able to unauthorize: " + rsp["raw_log"]
    )
    rsp = json.loads(
        cli.raw(
            "query",
            "circuit",
            "accounts",
            home=cli.data_dir,
            node=cli.node_rpc,
            output="json",
        )
    )
    assert rsp["accounts"] == [
        {
            "address": signer1_addr,
            "permissions": {},
        },
        {
            "address": "cro1sjcrmp0ngft2n2r3r4gcva4llfj8vjdnefdg4m",
            "permissions": {"level": "LEVEL_SUPER_ADMIN"},
        },
        {
            "address": "cro1jgt29q28ehyc6p0fd5wqhwswfxv59lhppz3v65",
            "permissions": {"level": "LEVEL_SUPER_ADMIN"},
        },
    ], "x/circuit account should be unauthorized after reset: " + str(rsp["accounts"])

    # use newly unauthorized account to disable MsgSend should fail
    rsp = cli.tx(
        "circuit",
        "disable",
        "/cosmos.bank.v1beta1.MsgSend",
        from_=signer1_addr,
        broadcast_mode="sync",
        output="json",
        wait_tx=True,
    )
    assert (
        rsp["code"] != 0
    ), "x/circuit newly unauthorized account should not be able to disable messages"
    rsp = json.loads(
        cli.raw(
            "query",
            "circuit",
            "disabled-list",
            home=cli.data_dir,
            node=cli.node_rpc,
            output="json",
        )
    )
    assert rsp == {}, "x/circuit disabled list should remain empty: " + str(rsp)

    # test disable 2 messages in CLI
    rsp = cli.tx(
        "circuit",
        "disable",
        "/cosmos.bank.v1beta1.MsgSend",
        "/cosmos.bank.v1beta1.MsgMultiSend",
        from_=ecosystem_addr,
        broadcast_mode="sync",
        output="json",
        wait_tx=True,
    )
    assert rsp["code"] == 0, (
        "x/circuit CLI should be able to disable 2 messages: " + rsp["raw_log"]
    )

    rsp = json.loads(
        cli.raw(
            "query",
            "circuit",
            "disabled-list",
            home=cli.data_dir,
            node=cli.node_rpc,
            output="json",
        )
    )
    assert rsp["disabled_list"] == [
        "/cosmos.bank.v1beta1.MsgMultiSend",
        "/cosmos.bank.v1beta1.MsgSend",
    ], "MsgSend and MsgMultiSend should be in the x/circuit disabled list: " + str(
        rsp["disabled_list"]
    )

    rsp = cli.tx(
        "circuit",
        "reset",
        "/cosmos.bank.v1beta1.MsgSend",
        "/cosmos.bank.v1beta1.MsgMultiSend",
        from_=ecosystem_addr,
        broadcast_mode="sync",
        output="json",
        wait_tx=True,
    )
    assert rsp["code"] == 0, (
        "x/circuit CLI should be able to reset 2 messages: " + rsp["raw_log"]
    )

    rsp = json.loads(
        cli.raw(
            "query",
            "circuit",
            "disabled-list",
            home=cli.data_dir,
            node=cli.node_rpc,
            output="json",
        )
    )
    assert rsp == {}, "x/circuit disabled list should be empty after reset: " + str(rsp)

    # test governance proposal for circuit breaker authorization
    # create a proposal to authorize signer2 as super admin
    proposal = {
        "messages": [
            {
                "@type": "/cosmos.circuit.v1.MsgAuthorizeCircuitBreaker",
                "granter": module_address(ModuleAccount.Gov.value),
                "grantee": signer2_addr,
                "permissions": {"level": "LEVEL_SUPER_ADMIN"},
            }
        ],
        "deposit": "1cro",
        "title": "Authorize Circuit Breaker",
        "summary": "Authorize signer2 as circuit breaker super admin",
    }
    rsp = cluster.gov_propose_since_cosmos_sdk_v0_50(
        "community", "submit-proposal", proposal, broadcast_mode="sync"
    )
    assert rsp["code"] == 0, (
        "should be able to submit x/circuit authorization proposal: " + rsp["raw_log"]
    )

    approve_proposal(cluster, rsp, msg="/cosmos.circuit.v1.MsgAuthorizeCircuitBreaker")

    rsp = json.loads(
        cli.raw(
            "query",
            "circuit",
            "accounts",
            home=cli.data_dir,
            node=cli.node_rpc,
            output="json",
        )
    )

    assert rsp["accounts"] == [
        {
            "address": signer2_addr,
            "permissions": {"level": "LEVEL_SUPER_ADMIN"},
        },
        {
            "address": signer1_addr,
            "permissions": {},
        },
        {
            "address": "cro1sjcrmp0ngft2n2r3r4gcva4llfj8vjdnefdg4m",
            "permissions": {"level": "LEVEL_SUPER_ADMIN"},
        },
        {
            "address": "cro1jgt29q28ehyc6p0fd5wqhwswfxv59lhppz3v65",
            "permissions": {"level": "LEVEL_SUPER_ADMIN"},
        },
    ], (
        "x/circuit newly authorized account should be in the accounts list after "
        + "proposal execution: "
        + str(rsp["accounts"])
    )

    # reset signer2's permissions back to LEVEL_NONE_UNSPECIFIED
    rsp = cli.tx(
        "circuit",
        "authorize",
        signer2_addr,
        "'{\"level\":0}'",
        from_=ecosystem_addr,
        broadcast_mode="sync",
        output="json",
        wait_tx=True,
    )
    assert rsp["code"] == 0, (
        "x/circuit super admin should be able to unauthorize: " + rsp["raw_log"]
    )

    rsp = json.loads(
        cli.raw(
            "query",
            "circuit",
            "accounts",
            home=cli.data_dir,
            node=cli.node_rpc,
            output="json",
        )
    )
    assert rsp["accounts"] == [
        {
            "address": signer2_addr,
            "permissions": {},
        },
        {
            "address": signer1_addr,
            "permissions": {},
        },
        {
            "address": "cro1sjcrmp0ngft2n2r3r4gcva4llfj8vjdnefdg4m",
            "permissions": {"level": "LEVEL_SUPER_ADMIN"},
        },
        {
            "address": "cro1jgt29q28ehyc6p0fd5wqhwswfxv59lhppz3v65",
            "permissions": {"level": "LEVEL_SUPER_ADMIN"},
        },
    ], "x/circuit account should be unauthorized after reset" + str(rsp["accounts"])


def submit_gov_proposal(cluster, proposer, msg_type, msg_body, title, summary):
    """Submit a governance proposal with a single message that has an authority field.

    Builds a standard proposal dict and submits it via
    gov_propose_since_cosmos_sdk_v0_50. Asserts the transaction
    succeeds and returns the response.
    """
    authority = module_address("gov")
    proposal = {
        "messages": [{"@type": msg_type, "authority": authority, **msg_body}],
        "deposit": "100000000basecro",
        "title": title,
        "summary": summary,
    }
    rsp = cluster.gov_propose_since_cosmos_sdk_v0_50(
        proposer, "submit-proposal", proposal
    )
    assert rsp["code"] == 0, rsp["raw_log"]
    return rsp


def find_event_proposal_id(events):
    for ev in events:
        if ev["type"] == "submit_proposal":
            attrs = {attr["key"]: attr["value"] for attr in ev["attributes"]}
            p_id = attrs["proposal_id"]
            assert p_id is not None, "Could not extract proposal ID from response"
            print(f"Proposal ID: {p_id}")
            return p_id
    return None


def check_proposal_exist(cluster, proposal_id, timeout_seconds=60):
    """Check if proposal exists with timeout mechanism"""
    start_time = time.time()

    while time.time() - start_time < timeout_seconds:
        try:
            proposal_info = cluster.query_proposal(proposal_id)
            print(f"Proposal info: {proposal_info}")
            return True
        except Exception as e:
            print(f"Error querying proposal: {e}")
            # If we can't query the proposal, it might not exist yet
            time.sleep(1)
    # If we reach here, timeout occurred
    raise TimeoutError(
        f"Timeout waiting for proposal {proposal_id} to become available "
        f"after {timeout_seconds} seconds"
    )
