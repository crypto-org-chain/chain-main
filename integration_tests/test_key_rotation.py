import json
import shlex
from dataclasses import dataclass
from datetime import timedelta
from pathlib import Path

import pytest
import requests
from dateutil.parser import isoparse
from pystarport.ports import rpc_port

from .utils import (
    ModuleAccount,
    approve_proposal,
    cluster_fixture,
    find_log_event_attrs,
    module_address,
    query_command,
    submit_gov_proposal,
    wait_for_block,
    wait_for_block_time,
    wait_for_fn,
    wait_for_node_synced,
    wait_for_port,
)

pytestmark = pytest.mark.normal

ROTATOR = 2
FEE_AMOUNT = 1000000
FEE = f"{FEE_AMOUNT}basecro"
NOT_SUPPORTED = "validator pubkey type is not supported"
MSG_UPDATE_CONSENSUS_PARAMS = "/cosmos.consensus.v1.MsgUpdateParams"


@pytest.fixture(scope="module")
def cluster(worker_index, pytestconfig, tmp_path_factory):
    "override cluster fixture for this test module"
    yield from cluster_fixture(
        Path(__file__).parent / "configs/key_rotation.jsonnet",
        worker_index,
        tmp_path_factory.mktemp("data"),
    )


@dataclass(frozen=True)
class ConsKey:
    pubkey: str
    addr: str
    hex_addr: str
    key_json: bytes


def cons_key(cluster, home):
    cli = cluster.cosmos_cli()
    key_file = Path(home) / "config/priv_validator_key.json"
    return ConsKey(
        pubkey=cli.raw("comet", "show-validator", home=home).decode().strip(),
        addr=cli.raw("comet", "show-address", home=home).decode().strip(),
        hex_addr=json.loads(key_file.read_text())["address"],
        key_json=key_file.read_bytes(),
    )


def new_cons_key(cluster, home, algo="ed25519"):
    cluster.cosmos_cli().raw(
        "init",
        "rotation",
        home=home,
        chain_id=cluster.chain_id,
        consensus_key_algo=algo,
    )
    return cons_key(cluster, home)


def rotate(cluster, key):
    return cluster.tx(
        "staking",
        "rotate-cons-pub-key",
        shlex.quote(key.pubkey),
        from_="validator",
        i=ROTATOR,
        gas=400000,
    )


def assert_rejected(rsp, err):
    assert rsp["code"] != 0 and err in rsp["raw_log"], rsp


def rpc(cluster, path, **params):
    url = f"http://127.0.0.1:{rpc_port(cluster.base_port(0))}/{path}"
    return requests.get(url, params=params, timeout=10).json()["result"]


def comet_validators(cluster):
    return {v["address"] for v in rpc(cluster, "validators")["validators"]}


def latest_signers(cluster):
    commit = rpc(cluster, "block")["block"]["last_commit"]
    return {s["validator_address"] for s in commit["signatures"]}


def operator_balance(cluster):
    return cluster.balance(cluster.address("validator", i=ROTATOR), "basecro")


def rotating_validator(cluster):
    return cluster.validator(cluster.address("validator", i=ROTATOR, bech="val"))


def staking_pubkey(cluster):
    return rotating_validator(cluster)["consensus_pubkey"]


def rotator_jailed(cluster):
    return rotating_validator(cluster).get("jailed", False)


def maturity(rotated):
    return isoparse(rotated["maturity_time"])


def wait_for_matured(cluster, rotated):
    # the event time is cut to seconds; the EndBlock prune uses the exact time
    wait_for_block_time(cluster, maturity(rotated) + timedelta(seconds=1))


def wait_for_applied(cluster, rotated, old, new):
    "wait until staking and CometBFT both use the new key"
    wait_for_block(cluster, int(rotated["apply_height"]))
    pubkey = staking_pubkey(cluster)
    assert json.loads(new.pubkey)["key"] in json.dumps(pubkey), pubkey

    def switched():
        vals = comet_validators(cluster)
        return new.hex_addr in vals and old.hex_addr not in vals

    wait_for_fn("CometBFT validator set switching keys", switched, timeout=30)


def restart_with_key(cluster, key):
    "restart the rotating node with key, keeping its last-signed state"
    cluster.supervisor.stopProcess(f"{cluster.chain_id}-node{ROTATOR}")
    (cluster.home(ROTATOR) / "config/priv_validator_key.json").write_bytes(key.key_json)
    cluster.supervisor.startProcess(f"{cluster.chain_id}-node{ROTATOR}")
    wait_for_port(rpc_port(cluster.base_port(ROTATOR)))
    wait_for_node_synced(cluster, ROTATOR)
    wait_for_fn(
        f"node{ROTATOR} signing with {key.addr}",
        lambda: key.hex_addr in latest_signers(cluster),
        timeout=60,
    )


def signing_info(cluster, key):
    return query_command(cluster, "slashing", "signing-info", key.addr)[
        "val_signing_info"
    ]


def consensus_params(cluster):
    return query_command(cluster, "consensus", "params")["params"]


def set_pub_key_types(cluster, types):
    params = consensus_params(cluster)
    params["validator"]["pub_key_types"] = types
    body = {k: params[k] for k in ("block", "evidence", "validator", "abci")}
    rsp = submit_gov_proposal(
        cluster,
        "community",
        MSG_UPDATE_CONSENSUS_PARAMS,
        body,
        "Allow ECDSA consensus keys",
        "Add ECDSA key types to validator pub_key_types",
    )
    approve_proposal(cluster, rsp, msg=MSG_UPDATE_CONSENSUS_PARAMS)
    assert consensus_params(cluster)["validator"]["pub_key_types"] == types


@pytest.mark.parametrize(
    "case, err",
    [
        ("ml_dsa_65", NOT_SUPPORTED),
        ("node0", "consensus pubkey is already in use by another validator"),
    ],
)
def test_rotation_rejected(cluster, tmp_path, case, err):
    assert consensus_params(cluster)["validator"]["pub_key_types"] == ["ed25519"]
    if case == "node0":
        key = cons_key(cluster, cluster.home(0))
    else:
        key = new_cons_key(cluster, tmp_path, algo=case)
    assert_rejected(rotate(cluster, key), err)


def test_rotate_consensus_key(cluster, tmp_path):
    old = cons_key(cluster, cluster.home(ROTATOR))
    new = new_cons_key(cluster, tmp_path / "new")
    assert old.hex_addr in comet_validators(cluster)
    old_info = signing_info(cluster, old)

    balance = operator_balance(cluster)
    rsp = rotate(cluster, new)
    assert rsp["code"] == 0, rsp["raw_log"]
    rotated = find_log_event_attrs(rsp["events"], "rotate_cons_pubkey")
    assert rotated["old_cons_addr"] == old.addr
    assert rotated["new_cons_addr"] == new.addr
    assert rotated["fee_burned"] == FEE
    burned = find_log_event_attrs(
        rsp["events"],
        "burn",
        lambda attrs: attrs["burner"]
        == module_address(ModuleAccount.KeyRotationFeePool.value),
    )
    assert burned and burned["amount"] == FEE, rsp["events"]
    assert balance - operator_balance(cluster) == FEE_AMOUNT

    early = new_cons_key(cluster, tmp_path / "early")
    assert cluster.block_time() < maturity(
        rotated
    ), "the first rotation matured before the second was sent; raise unbonding_time"
    assert_rejected(
        rotate(cluster, early),
        "max consensus pubkey rotations within the unbonding period",
    )

    wait_for_applied(cluster, rotated, old, new)
    restart_with_key(cluster, new)
    info = signing_info(cluster, new)
    assert info["address"] == new.addr
    # a fresh record would start at the current height; JSON omits a zero height
    assert info.get("start_height", "0") == old_info.get("start_height", "0")
    with pytest.raises(AssertionError, match="not found"):
        signing_info(cluster, old)
    assert not rotator_jailed(cluster)

    wait_for_matured(cluster, rotated)
    # the old key stays locked for the evidence window, which outlasts unbonding
    assert_rejected(
        rotate(cluster, old),
        "consensus pubkey was previously rotated away from",
    )


def test_rotate_to_ecdsa(cluster, tmp_path):
    ecdsa = ["secp256k1", "secp256k1eth"]
    assert_rejected(
        rotate(cluster, new_cons_key(cluster, tmp_path / "early", ecdsa[0])),
        NOT_SUPPORTED,
    )

    set_pub_key_types(cluster, ["ed25519", *ecdsa])
    assert_rejected(
        rotate(cluster, new_cons_key(cluster, tmp_path / "mldsa", "ml_dsa_65")),
        NOT_SUPPORTED,
    )

    rotated = None
    for algo in ecdsa:
        if rotated:
            wait_for_matured(cluster, rotated)
        current = cons_key(cluster, cluster.home(ROTATOR))
        key = new_cons_key(cluster, tmp_path / algo, algo)
        rsp = rotate(cluster, key)
        assert rsp["code"] == 0, rsp["raw_log"]
        rotated = find_log_event_attrs(rsp["events"], "rotate_cons_pubkey")
        assert rotated["new_cons_addr"] == key.addr
        wait_for_applied(cluster, rotated, current, key)
        restart_with_key(cluster, key)
        assert not rotator_jailed(cluster)
