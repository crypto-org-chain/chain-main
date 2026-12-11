import json
import shlex
from contextlib import contextmanager
from dataclasses import dataclass
from datetime import timedelta
from pathlib import Path

import requests
from dateutil.parser import isoparse
from pystarport.ports import rpc_port

from .utils import (
    approve_proposal,
    find_log_event_attrs,
    query_command,
    submit_gov_proposal,
    wait_for_block,
    wait_for_block_time,
    wait_for_fn,
    wait_for_node_synced,
    wait_for_port,
)

MLDSA = "ml_dsa_65"
# an ML-DSA account's first tx stores its 1952-byte public key, over the CLI default gas
MLDSA_GAS = 400000
NOT_SUPPORTED = "validator pubkey type is not supported"
MSG_UPDATE_CONSENSUS_PARAMS = "/cosmos.consensus.v1.MsgUpdateParams"


@dataclass(frozen=True)
class ConsKey:
    pubkey: str
    addr: str
    hex_addr: str
    key_json: bytes


def cons_key(cluster, home, cli=None):
    cli = cli or cluster.cosmos_cli()
    key_file = Path(home) / "config/priv_validator_key.json"
    return ConsKey(
        pubkey=cli.raw("comet", "show-validator", home=home).decode().strip(),
        addr=cli.raw("comet", "show-address", home=home).decode().strip(),
        hex_addr=json.loads(key_file.read_text())["address"],
        key_json=key_file.read_bytes(),
    )


def new_cons_key(cluster, home, algo="ed25519", cli=None):
    "generate a consensus key in a scratch home; cli picks the binary"
    cli = cli or cluster.cosmos_cli()
    cli.raw(
        "init",
        "rotation",
        home=home,
        chain_id=cluster.chain_id,
        consensus_key_algo=algo,
    )
    return cons_key(cluster, home, cli)


def rotate(cluster, key, i, cli=None):
    return (cli or cluster.cosmos_cli(i)).tx(
        "staking",
        "rotate-cons-pub-key",
        shlex.quote(key.pubkey),
        from_="validator",
        gas=400000,
    )


def assert_rejected(rsp, err):
    assert rsp["code"] != 0 and err in rsp["raw_log"], rsp


def rpc(cluster, path, **params):
    url = f"http://127.0.0.1:{rpc_port(cluster.base_port(0))}/{path}"
    return requests.get(url, params=params, timeout=10).json()["result"]


def comet_validator_set(cluster):
    "CometBFT validators of the latest block, keyed by hex address"
    vals = rpc(cluster, "validators", per_page=100)["validators"]
    return {v["address"]: v for v in vals}


def comet_validators(cluster):
    return set(comet_validator_set(cluster))


def latest_signers(cluster):
    commit = rpc(cluster, "block")["block"]["last_commit"]
    return {s["validator_address"] for s in commit["signatures"]}


def validator_info(cluster, i):
    return cluster.validator(cluster.address("validator", i=i, bech="val"))


def staking_pubkey(cluster, i):
    return validator_info(cluster, i)["consensus_pubkey"]


def jailed(cluster, i):
    return validator_info(cluster, i).get("jailed", False)


def maturity(rotated):
    return isoparse(rotated["maturity_time"])


def wait_for_matured(cluster, rotated):
    # the event time is cut to seconds; the EndBlock prune uses the exact time
    wait_for_block_time(cluster, maturity(rotated) + timedelta(seconds=1))


def wait_for_applied(cluster, rotated, old, new, i):
    "wait until staking and CometBFT both use the new key"
    wait_for_block(cluster, int(rotated["apply_height"]))
    pubkey = staking_pubkey(cluster, i)
    assert json.loads(new.pubkey)["key"] in json.dumps(pubkey), pubkey

    def switched():
        vals = comet_validators(cluster)
        return new.hex_addr in vals and old.hex_addr not in vals

    wait_for_fn("CometBFT validator set switching keys", switched, timeout=30)


def node_process(cluster, i):
    return f"{cluster.chain_id}-node{i}"


def priv_validator_key_file(cluster, i):
    return cluster.home(i) / "config/priv_validator_key.json"


@contextmanager
def node_stopped(cluster, i):
    "stop node i for the block, then restart it and wait until it has synced"
    cluster.supervisor.stopProcess(node_process(cluster, i))
    try:
        yield
    finally:
        cluster.supervisor.startProcess(node_process(cluster, i))
        wait_for_port(rpc_port(cluster.base_port(i)))
        wait_for_node_synced(cluster, i)


def restart_with_key(cluster, key, i):
    "restart node i with key, keeping its last-signed state"
    with node_stopped(cluster, i):
        priv_validator_key_file(cluster, i).write_bytes(key.key_json)
    wait_for_fn(
        f"node{i} signing with {key.addr}",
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
        "Update validator pub_key_types",
        f"Set validator pub_key_types to {', '.join(types)}",
    )
    approve_proposal(cluster, rsp, msg=MSG_UPDATE_CONSENSUS_PARAMS)
    assert consensus_params(cluster)["validator"]["pub_key_types"] == types


def apply_rotation(cluster, rotated, old, new, i):
    "wait for the rotation to take effect, then sign with the new key on node i"
    wait_for_applied(cluster, rotated, old, new, i)
    restart_with_key(cluster, new, i)


def rotate_and_apply(cluster, new, i):
    "rotate validator i to new and restart its node with it; returns the event"
    old = cons_key(cluster, cluster.home(i))
    rsp = rotate(cluster, new, i)
    assert rsp["code"] == 0, rsp["raw_log"]
    rotated = find_log_event_attrs(rsp["events"], "rotate_cons_pubkey")
    assert rotated["old_cons_addr"] == old.addr, rotated
    assert rotated["new_cons_addr"] == new.addr, rotated
    apply_rotation(cluster, rotated, old, new, i)
    return rotated
