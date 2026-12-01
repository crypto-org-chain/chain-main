import base64
import json
import tempfile
import time
from datetime import timedelta
from pathlib import Path

import pytest

from .cosmoscli import CosmosCLI
from .key_rotation_helpers import (
    MLDSA,
    NOT_SUPPORTED,
    assert_rejected,
    comet_validator_set,
    comet_validators,
    cons_key,
    consensus_params,
    jailed,
    new_cons_key,
    node_stopped,
    priv_validator_key_file,
    rotate,
    rotate_and_apply,
    rpc,
    set_pub_key_types,
    signing_info,
    staking_pubkey,
    validator_info,
    wait_for_matured,
)
from .utils import (
    cluster_fixture,
    query_command,
    sign_single_tx_with_options,
    unwrap_account,
    wait_for_block,
    wait_for_block_time,
    wait_for_fn,
)

pytestmark = pytest.mark.normal

MLDSA_PUBKEY_TYPE = "/cosmos.crypto.mldsa65.PubKey"
MLDSA_COMET_PUBKEY_TYPE = "cometbft/PubKeyMlDsa65"
MLDSA_PUBKEY_TYPES = (MLDSA_PUBKEY_TYPE, MLDSA_COMET_PUBKEY_TYPE)
SECP256K1_SIGNER = "launch"
MLDSA_PUBKEY_SIZE = 1952
MLDSA_SIGNATURE_SIZE = 3309
BLOCK_ID_FLAG_COMMIT = 2

ROTATOR = 2
OFFLINE = 1
EQUIVOCATOR = 3
CHECKED_BLOCKS = 5
CRO = 100000000
FEE = 1000
# storing the 1952-byte public key on the first tx exceeds the CLI default of 200000
MLDSA_GAS = 400000
DEFAULT_GAS = 200000
UNBONDING = timedelta(seconds=10)


@pytest.fixture(scope="module")
def cluster(worker_index, pytestconfig, tmp_path_factory):
    "override cluster fixture for this test module"
    yield from cluster_fixture(
        Path(__file__).parent / "configs/mldsa.jsonnet",
        worker_index,
        tmp_path_factory.mktemp("data"),
    )


def b64len(value):
    return len(base64.b64decode(value))


def commit_signatures(cluster, height):
    commit = rpc(cluster, "commit", height=height)["signed_header"]["commit"]
    return {
        s["validator_address"]: s
        for s in commit["signatures"]
        if s["block_id_flag"] == BLOCK_ID_FLAG_COMMIT
    }


def create_validator(cluster, key, from_):
    options = {
        "pubkey": json.loads(key.pubkey),
        "amount": "1cro",
        "moniker": f"mldsa-{key.addr[-6:]}",
        "commission-rate": "0.1",
        "commission-max-rate": "0.2",
        "commission-max-change-rate": "0.01",
        "min-self-delegation": "1",
    }
    with tempfile.NamedTemporaryFile("w", suffix=".json") as fp:
        json.dump(options, fp)
        fp.flush()
        return cluster.tx(
            "staking", "create-validator", fp.name, from_=from_, gas=400000
        )


def add_mldsa_key(cluster, name, mnemonic=None, cli=None):
    cli = cli or cluster.cosmos_cli()
    key = cli.create_account(name, mnemonic=mnemonic, key_type=MLDSA)
    assert json.loads(key["pubkey"])["@type"] == MLDSA_PUBKEY_TYPE, key
    return key


def fund(cluster, addr, amount="3cro"):
    rsp = cluster.transfer(cluster.address("ecosystem"), addr, amount)
    assert rsp["code"] == 0, rsp["raw_log"]


def add_mldsa_account(cluster, name):
    addr = add_mldsa_key(cluster, name)["address"]
    fund(cluster, addr)
    return addr


def account(cluster, addr):
    return unwrap_account(cluster.account(addr))


def account_pubkey(cluster, addr):
    "(type, base64 key) of the stored public key, in proto or amino JSON"
    acct = account(cluster, addr)
    pubkey = acct.get("pub_key") or acct.get("public_key")
    assert pubkey, acct
    if "@type" in pubkey:
        return pubkey["@type"], pubkey["key"]
    return pubkey["type"], pubkey["value"]


def pubkey_type(pubkey):
    "the type of a staking or account public key in proto or amino JSON"
    return pubkey.get("@type") or pubkey.get("type")


def query_tx(cluster, txhash):
    return query_command(cluster, "tx", txhash)


def write_json(path, data):
    path.write_text(json.dumps(data))
    return path


def ensure_mldsa_enabled(cluster):
    types = consensus_params(cluster)["validator"]["pub_key_types"]
    if MLDSA not in types:
        set_pub_key_types(cluster, [*types, MLDSA])


# --- consensus keys stay ed25519-only until governance opts in ---


def test_validator_mldsa_disabled_by_default(cluster, tmp_path):
    assert consensus_params(cluster)["validator"]["pub_key_types"] == ["ed25519"]
    key = new_cons_key(cluster, tmp_path, MLDSA)
    assert json.loads(key.pubkey)["@type"] == MLDSA_PUBKEY_TYPE

    assert_rejected(rotate(cluster, key, ROTATOR), NOT_SUPPORTED)
    assert_rejected(create_validator(cluster, key, "launch"), NOT_SUPPORTED)

    assert key.hex_addr not in comet_validators(cluster)
    assert all(
        v["pub_key"]["type"] == "tendermint/PubKeyEd25519"
        for v in comet_validator_set(cluster).values()
    )
    with pytest.raises(AssertionError):
        cluster.validator(cluster.address("launch", bech="val"))


# --- account keys work without any governance switch ---


@pytest.mark.parametrize("sign_mode", ["direct", "amino-json"])
def test_account_mldsa_tx(cluster, sign_mode):
    assert consensus_params(cluster)["validator"]["pub_key_types"] == ["ed25519"]
    params = query_command(cluster, "auth", "params")["params"]
    assert str(params["sig_verify_cost_mldsa65"]) == "750", params

    addr = add_mldsa_account(cluster, f"mldsa-{sign_mode}")
    to = cluster.address("launch")
    before = cluster.balance(to)
    rsp = cluster.transfer(addr, to, "1cro", sign_mode=sign_mode, gas=MLDSA_GAS)
    assert rsp["code"] == 0, rsp["raw_log"]
    assert cluster.balance(to) == before + CRO

    key_type, key = account_pubkey(cluster, addr)
    assert key_type in MLDSA_PUBKEY_TYPES
    assert b64len(key) == MLDSA_PUBKEY_SIZE
    first = query_tx(cluster, rsp["txhash"])
    assert [b64len(s) for s in first["tx"]["signatures"]] == [MLDSA_SIGNATURE_SIZE]
    print("first ML-DSA tx gas_used:", first["gas_used"])
    assert int(first["gas_used"]) > DEFAULT_GAS, first["gas_used"]

    # the second tx is verified against the stored public key
    rsp = cluster.transfer(addr, to, "1cro", sign_mode=sign_mode, gas=MLDSA_GAS)
    assert rsp["code"] == 0, rsp["raw_log"]
    assert cluster.balance(to) == before + 2 * CRO


def test_account_mldsa_bad_signature_rejected(cluster):
    cli = cluster.cosmos_cli()
    addr = add_mldsa_account(cluster, "mldsa-tampered")
    to = cluster.address("launch")
    # the first tx stores the public key, so the tampered tx is checked against it
    assert cluster.transfer(addr, to, "1cro", gas=MLDSA_GAS)["code"] == 0
    sequence = account(cluster, addr)["sequence"]
    balance = cluster.balance(addr)

    tx = cluster.transfer(addr, to, "1cro", generate_only=True, gas=MLDSA_GAS)
    signed = cli.sign_tx_json(tx, addr)
    sig = bytearray(base64.b64decode(signed["signatures"][0]))
    sig[len(sig) // 2] ^= 1
    signed["signatures"][0] = base64.b64encode(sig).decode()

    rsp = cli.broadcast_tx_json(signed)
    assert rsp["code"] == 4 and "signature verification failed" in rsp["raw_log"], rsp
    assert account(cluster, addr)["sequence"] == sequence
    assert cluster.balance(addr) == balance


def test_account_mldsa_recover_is_deterministic(cluster, tmp_path):
    "wallets must restore the same ML-DSA account from the mnemonic"
    created = add_mldsa_key(cluster, "mldsa-restore")
    wallet = CosmosCLI(
        tmp_path, cluster.node_rpc(0), chain_id=cluster.chain_id, cmd=cluster.cmd
    )
    restored = add_mldsa_key(cluster, "restored", created["mnemonic"], cli=wallet)
    assert restored["address"] == created["address"]
    assert restored["pubkey"] == created["pubkey"]

    secp = wallet.create_account("secp-restore", mnemonic=created["mnemonic"])
    assert secp["address"] != created["address"]


def test_secp256k1_gas_auto_baseline(cluster):
    "the default --gas auto is enough for a secp256k1 account"
    rsp = cluster.transfer(
        cluster.address(SECP256K1_SIGNER),
        cluster.address("community"),
        "1basecro",
        gas="auto",
    )
    assert rsp["code"] == 0, rsp["raw_log"]


@pytest.mark.xfail(
    strict=True,
    reason="simulation underestimates ML-DSA-65 txs, so --gas auto runs out of gas",
)
@pytest.mark.parametrize("first_tx", [True, False], ids=["new-account", "known-key"])
def test_account_mldsa_gas_auto(cluster, first_tx):
    addr = add_mldsa_account(cluster, f"mldsa-gas-auto-{first_tx}")
    to = cluster.address("launch")
    if not first_tx:
        assert cluster.transfer(addr, to, "1cro", gas=MLDSA_GAS)["code"] == 0
    rsp = cluster.transfer(addr, to, "1cro", gas="auto")
    assert rsp["code"] == 0, rsp["raw_log"]


@pytest.mark.parametrize("first_tx", [True, False], ids=["new-account", "known-key"])
def test_account_mldsa_gas_auto_with_adjustment(cluster, first_tx):
    "a 20% adjustment covers the gap; a new account's first tx needs about 13% more"
    addr = add_mldsa_account(cluster, f"mldsa-gas-adjust-{first_tx}")
    to = cluster.address("launch")
    if not first_tx:
        assert cluster.transfer(addr, to, "1cro", gas=MLDSA_GAS)["code"] == 0
    rsp = cluster.transfer(addr, to, "1cro", gas="auto", gas_adjustment="1.2")
    assert rsp["code"] == 0, rsp["raw_log"]


@pytest.mark.parametrize("cosigner", ["mldsa", "secp256k1"])
def test_account_mldsa_multisig(cluster, tmp_path, cosigner):
    signer1 = f"mldsa-ms-{cosigner}-1"
    add_mldsa_key(cluster, signer1)
    signer2 = SECP256K1_SIGNER
    if cosigner == "mldsa":
        signer2 = f"mldsa-ms-{cosigner}-2"
        add_mldsa_key(cluster, signer2)
    name = f"multi-{cosigner}"
    cluster.make_multisig(name, signer1, signer2)
    multi = cluster.address(name)
    fund(cluster, multi)

    to = cluster.address("launch")
    before = cluster.balance(to)
    tx = cluster.transfer(multi, to, "1cro", generate_only=True, gas=600000)
    tx_file = write_json(tmp_path / "tx.json", tx)
    sig1 = write_json(
        tmp_path / "sig1.json", cluster.sign_multisig_tx(tx_file, multi, signer1)
    )
    sig2 = write_json(
        tmp_path / "sig2.json", cluster.sign_multisig_tx(tx_file, multi, signer2)
    )
    signed = cluster.combine_multisig_tx(tx_file, name, sig1, sig2)
    rsp = cluster.cosmos_cli().broadcast_tx_json(signed)
    assert rsp["code"] == 0, rsp["raw_log"]
    assert cluster.balance(to) == before + CRO


def test_account_mldsa_fee_payer(cluster, tmp_path):
    "a secp256k1 sender and an ML-DSA fee payer sign the same tx"
    payer = add_mldsa_account(cluster, "mldsa-fee-payer")
    sender = cluster.address(SECP256K1_SIGNER)
    to = cluster.address("community")
    balances = {a: cluster.balance(a) for a in (payer, sender, to)}

    tx = cluster.transfer(
        sender, to, "1cro", generate_only=True, fees=f"{FEE}basecro", gas=MLDSA_GAS
    )
    tx["auth_info"]["fee"]["payer"] = payer
    # each signer must sign the other's signer info, which direct mode cannot do
    partial = sign_single_tx_with_options(
        cluster,
        write_json(tmp_path / "tx.json", tx),
        SECP256K1_SIGNER,
        sign_mode="amino-json",
    )
    signed = sign_single_tx_with_options(
        cluster,
        write_json(tmp_path / "partial.json", partial),
        payer,
        sign_mode="amino-json",
    )
    rsp = cluster.cosmos_cli().broadcast_tx_json(signed)
    assert rsp["code"] == 0, rsp["raw_log"]

    assert cluster.balance(payer) == balances[payer] - FEE
    assert cluster.balance(sender) == balances[sender] - CRO
    assert cluster.balance(to) == balances[to] + CRO


def test_account_mldsa_feegrant(cluster):
    grantee = add_mldsa_account(cluster, "mldsa-grantee")
    granter = cluster.address("ecosystem")
    rsp = cluster.tx("feegrant", "grant", granter, grantee, from_=granter)
    assert rsp["code"] == 0, rsp["raw_log"]

    to = cluster.address("launch")
    granter_before = cluster.balance(granter)
    grantee_before = cluster.balance(grantee)
    rsp = cluster.transfer(
        grantee,
        to,
        "1cro",
        fees=f"{FEE}basecro",
        fee_granter=granter,
        gas=MLDSA_GAS,
    )
    assert rsp["code"] == 0, rsp["raw_log"]
    assert cluster.balance(granter) == granter_before - FEE
    assert cluster.balance(grantee) == grantee_before - CRO


def test_account_mldsa_authz(cluster, tmp_path):
    "an ML-DSA grantee executes a send on behalf of a secp256k1 granter"
    grantee = add_mldsa_account(cluster, "mldsa-authz")
    granter = cluster.address("ecosystem")
    rsp = cluster.tx(
        "authz", "grant", grantee, "send", spend_limit="2cro", from_=granter
    )
    assert rsp["code"] == 0, rsp["raw_log"]

    to = cluster.address("launch")
    before = cluster.balance(to)
    granter_before = cluster.balance(granter)
    msg = cluster.transfer(granter, to, "1cro", generate_only=True)
    tx_file = write_json(tmp_path / "exec.json", msg)
    rsp = cluster.tx("authz", "exec", str(tx_file), from_=grantee, gas=400000)
    assert rsp["code"] == 0, rsp["raw_log"]
    assert cluster.balance(to) == before + CRO
    assert cluster.balance(granter) == granter_before - CRO


def test_account_mldsa_vesting_delegate(cluster):
    "an ML-DSA owner of a vesting account can delegate its locked coins"
    owner = add_mldsa_key(cluster, "mldsa-vesting")["address"]
    end_time = int(time.time()) + 3600
    rsp = cluster.tx(
        "vesting",
        "create-vesting-account",
        owner,
        "5cro",
        str(end_time),
        from_="ecosystem",
    )
    assert rsp["code"] == 0, rsp["raw_log"]

    val = cluster.address("validator", i=0, bech="val")
    rsp = cluster.tx("staking", "delegate", val, "2cro", from_=owner, gas=2 * MLDSA_GAS)
    assert rsp["code"] == 0, rsp["raw_log"]
    delegation = query_command(cluster, "staking", "delegation", owner, val)
    assert int(delegation["delegation_response"]["balance"]["amount"]) == 2 * CRO


# --- consensus keys after governance enables ML-DSA ---


def test_validator_mldsa_enabled_by_gov(cluster, tmp_path):
    set_pub_key_types(cluster, ["ed25519", MLDSA])
    new = new_cons_key(cluster, tmp_path, MLDSA)
    rotate_and_apply(cluster, new, ROTATOR)

    assert pubkey_type(staking_pubkey(cluster, ROTATOR)) in MLDSA_PUBKEY_TYPES
    comet_pubkey = comet_validator_set(cluster)[new.hex_addr]["pub_key"]
    assert comet_pubkey["type"] == MLDSA_COMET_PUBKEY_TYPE
    assert b64len(comet_pubkey["value"]) == MLDSA_PUBKEY_SIZE
    missed = signing_info(cluster, new).get("missed_blocks_counter", "0")

    offline = cons_key(cluster, cluster.home(OFFLINE))
    # without node1 the rest is 20/25 and without node2 too only 15/25, so each
    # block below commits only if node2's ML-DSA precommit is verified and counted
    with node_stopped(cluster, OFFLINE):
        start = cluster.block_height()
        wait_for_block(cluster, start + CHECKED_BLOCKS + 1, timeout=60)
        for height in range(start + 1, start + CHECKED_BLOCKS + 1):
            sigs = commit_signatures(cluster, height)
            assert offline.hex_addr not in sigs, height
            assert new.hex_addr in sigs, (height, sigs.keys())
            assert b64len(sigs[new.hex_addr]["signature"]) == MLDSA_SIGNATURE_SIZE

    assert not jailed(cluster, ROTATOR)
    assert signing_info(cluster, new).get("missed_blocks_counter", "0") == missed


def test_rotate_mldsa_back_to_ed25519(cluster, tmp_path):
    "the reverse rotation works, and the ML-DSA key stays locked afterwards"
    ensure_mldsa_enabled(cluster)
    old = cons_key(cluster, cluster.home(ROTATOR))
    assert json.loads(old.pubkey)["@type"] == MLDSA_PUBKEY_TYPE
    # the rotation in the previous test must leave the unbonding window
    wait_for_block_time(cluster, cluster.block_time() + UNBONDING)

    new = new_cons_key(cluster, tmp_path / "ed25519")
    rotated = rotate_and_apply(cluster, new, ROTATOR)
    assert comet_validator_set(cluster)[new.hex_addr]["pub_key"]["type"] == (
        "tendermint/PubKeyEd25519"
    )
    assert not jailed(cluster, ROTATOR)

    wait_for_matured(cluster, rotated)
    assert_rejected(
        rotate(cluster, old, ROTATOR),
        "consensus pubkey was previously rotated away from",
    )


@pytest.mark.byzantine
def test_mldsa_double_sign_slashed(cluster, tmp_path):
    "equivocation with an ML-DSA key yields valid evidence and tombstones the signer"
    ensure_mldsa_enabled(cluster)
    key = new_cons_key(cluster, tmp_path, MLDSA)
    rotate_and_apply(cluster, key, EQUIVOCATOR)
    val = cluster.address("validator", i=EQUIVOCATOR, bech="val")
    tokens = int(validator_info(cluster, EQUIVOCATOR)["tokens"])
    start = cluster.block_height()

    # node1 signs with node3's key; the chain keeps 2/3 through the jailing
    key_file = priv_validator_key_file(cluster, OFFLINE)
    own_key = key_file.read_bytes()
    with node_stopped(cluster, OFFLINE):
        key_file.write_bytes(key.key_json)
    try:
        wait_for_fn(
            "ML-DSA equivocator jailed",
            lambda: cluster.validator(val).get("jailed", False),
            timeout=300,
        )
    finally:
        with node_stopped(cluster, OFFLINE):
            key_file.write_bytes(own_key)

    info = signing_info(cluster, key)
    assert info.get("tombstoned"), info
    assert int(cluster.validator(val)["tokens"]) == tokens * 95 // 100

    # x/evidence keeps only the infraction; the ML-DSA votes live in the block
    votes = [
        ev["value"][side]
        for height in range(start, cluster.block_height() + 1)
        for ev in rpc(cluster, "block", height=height)["block"]["evidence"]["evidence"]
        if ev["type"] == "tendermint/DuplicateVoteEvidence"
        for side in ("vote_a", "vote_b")
        if ev["value"][side]["validator_address"] == key.hex_addr
    ]
    assert len(votes) >= 2, "no DuplicateVoteEvidence for the ML-DSA key"
    assert all(b64len(v["signature"]) == MLDSA_SIGNATURE_SIZE for v in votes)


def test_create_mldsa_validator_after_gov(cluster, tmp_path):
    ensure_mldsa_enabled(cluster)
    key = new_cons_key(cluster, tmp_path, MLDSA)
    rsp = create_validator(cluster, key, "launch")
    assert rsp["code"] == 0, rsp["raw_log"]

    wait_for_fn(
        "ML-DSA validator joining the CometBFT set",
        lambda: key.hex_addr in comet_validators(cluster),
        timeout=30,
    )
    comet_pubkey = comet_validator_set(cluster)[key.hex_addr]["pub_key"]
    assert comet_pubkey["type"] == MLDSA_COMET_PUBKEY_TYPE
    validator = cluster.validator(cluster.address("launch", bech="val"))
    assert pubkey_type(validator["consensus_pubkey"]) in MLDSA_PUBKEY_TYPES
