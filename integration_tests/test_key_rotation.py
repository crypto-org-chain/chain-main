from datetime import timedelta
from pathlib import Path

import pytest

from . import key_rotation_helpers as kr
from .key_rotation_helpers import (
    MLDSA,
    NOT_SUPPORTED,
    apply_rotation,
    assert_rejected,
    comet_validators,
    cons_key,
    consensus_params,
    maturity,
    new_cons_key,
    rotate_and_apply,
    rpc,
    set_pub_key_types,
    signing_info,
    wait_for_matured,
)
from .tieredrewards_helpers import fund_pool, pool_balance
from .utils import (
    ModuleAccount,
    cluster_fixture,
    find_log_event_attrs,
    module_address,
    wait_for_block_time,
)

pytestmark = pytest.mark.normal

ROTATOR = 2
FEE_AMOUNT = 1000000
FEE = f"{FEE_AMOUNT}basecro"
TOP_UP_EVENT = "chainmain.tieredrewards.v1.EventBaseRewardsTopUp"


@pytest.fixture(scope="module")
def cluster(worker_index, pytestconfig, tmp_path_factory):
    "override cluster fixture for this test module"
    yield from cluster_fixture(
        Path(__file__).parent / "configs/key_rotation.jsonnet",
        worker_index,
        tmp_path_factory.mktemp("data"),
    )


def rotate(cluster, key):
    return kr.rotate(cluster, key, ROTATOR)


def operator_balance(cluster):
    return cluster.balance(cluster.address("validator", i=ROTATOR), "basecro")


def rotator_jailed(cluster):
    return kr.jailed(cluster, ROTATOR)


def test_rotation_to_key_in_use_rejected(cluster):
    assert_rejected(
        rotate(cluster, cons_key(cluster, cluster.home(0))),
        "consensus pubkey is already in use by another validator",
    )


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

    apply_rotation(cluster, rotated, old, new, ROTATOR)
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
    assert consensus_params(cluster)["validator"]["pub_key_types"] == ["ed25519"]
    assert_rejected(
        rotate(cluster, new_cons_key(cluster, tmp_path / "early", ecdsa[0])),
        NOT_SUPPORTED,
    )

    set_pub_key_types(cluster, ["ed25519", *ecdsa])
    assert_rejected(
        rotate(cluster, new_cons_key(cluster, tmp_path / "mldsa", MLDSA)),
        NOT_SUPPORTED,
    )

    rotated = None
    for algo in ecdsa:
        if rotated:
            wait_for_matured(cluster, rotated)
        key = new_cons_key(cluster, tmp_path / algo, algo)
        rotated = rotate_and_apply(cluster, key, ROTATOR)
        assert not rotator_jailed(cluster)


def topped_up(cluster, height):
    events = rpc(cluster, "block_results", height=height)["finalize_block_events"]
    return any(e["type"] == TOP_UP_EVENT for e in events)


def test_base_rewards_top_up_across_rotation(cluster, tmp_path):
    rsp = fund_pool(cluster, "ecosystem", "10cro")
    assert rsp["code"] == 0, rsp["raw_log"]
    wait_for_block_time(cluster, cluster.block_time() + timedelta(seconds=21))

    new = new_cons_key(cluster, tmp_path / "new")
    rotated = rotate_and_apply(cluster, new, ROTATOR)

    apply_height = int(rotated["apply_height"])
    for height in range(apply_height - 1, apply_height + 3):
        assert topped_up(cluster, height), f"no base rewards top-up at {height}"
    assert pool_balance(cluster) > 0, "the pool ran dry, so top-ups may have stopped"
