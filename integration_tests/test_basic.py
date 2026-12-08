import pytest
import requests
from pystarport.ports import api_port

from .utils import find_log_event_attrs, wait_for_block

pytestmark = pytest.mark.normal


def test_simple(cluster):
    """
    - check number of validators
    - check vesting account status
    """
    assert len(cluster.validators()) == 2

    # check vesting account
    addr = cluster.address("reserve")
    account = cluster.account(addr)["account"]
    assert account["type"] == "/cosmos.vesting.v1beta1.DelayedVestingAccount"
    assert account["value"]["base_vesting_account"]["original_vesting"] == [
        {"denom": "basecro", "amount": "20000000000"}
    ]


def test_transfer(cluster):
    """
    check simple transfer tx success
    - send 1cro from community to reserve
    """
    community_addr = cluster.address("community")
    reserve_addr = cluster.address("reserve")
    community_balance = cluster.balance(community_addr)
    reserve_balance = cluster.balance(reserve_addr)
    initial_community_addr_tx_count = len(cluster.query_all_txs(community_addr)["txs"])
    initial_reserve_addr_tx_count = len(cluster.query_all_txs(reserve_addr)["txs"])

    rsp = cluster.transfer(community_addr, reserve_addr, "1cro")
    ev = find_log_event_attrs(rsp["events"], "message")
    assert ev == {
        "action": "/cosmos.bank.v1beta1.MsgSend",
        "sender": community_addr,
        "module": "bank",
        "msg_index": "0",
    }, ev
    ev = find_log_event_attrs(rsp["events"], "coin_spent")
    assert ev == {
        "spender": community_addr,
        "amount": "100000000basecro",
        "msg_index": "0",
    }, ev
    ev = find_log_event_attrs(rsp["events"], "coin_received")
    assert ev == {
        "receiver": reserve_addr,
        "amount": "100000000basecro",
        "msg_index": "0",
    }, ev
    ev = find_log_event_attrs(rsp["events"], "transfer")
    assert ev == {
        "recipient": reserve_addr,
        "sender": community_addr,
        "amount": "100000000basecro",
        "msg_index": "0",
    }, ev
    ev = find_log_event_attrs(
        rsp["events"],
        "message",
        lambda attrs: "action" not in attrs,
    )
    assert ev == {
        "sender": community_addr,
        "msg_index": "0",
    }, ev

    assert cluster.balance(community_addr) == community_balance - 100000000
    assert cluster.balance(reserve_addr) == reserve_balance + 100000000
    updated_community_addr_tx_count = len(cluster.query_all_txs(community_addr)["txs"])
    assert updated_community_addr_tx_count == initial_community_addr_tx_count + 1
    updated_reserve_addr_tx_count = len(cluster.query_all_txs(reserve_addr)["txs"])
    assert updated_reserve_addr_tx_count == initial_reserve_addr_tx_count + 1

    # the tx emits message.sender twice; search must count and return it once
    url = f"http://127.0.0.1:{api_port(cluster.base_port(0))}/cosmos/tx/v1beta1/txs"
    query = f"message.sender='{community_addr}'"
    all_txs = requests.get(url, params={"query": query, "limit": 100}).json()
    hashes = [tx["txhash"] for tx in all_txs["tx_responses"]]
    assert len(hashes) == len(set(hashes)) == int(all_txs["total"])
    newest = requests.get(
        url, params={"query": query, "limit": 1, "order_by": "ORDER_BY_DESC"}
    ).json()
    assert newest["total"] == all_txs["total"]
    assert newest["tx_responses"][0]["txhash"] == rsp["txhash"]


def test_supply_summary(cluster):
    """
    Effective supply is bank supply minus the burn-address balance; without a reserve
    burn configuration there is no cap
    """
    summary = cluster.supply("summary")
    assert summary["denom"] == "basecro"
    total = int(summary["total_supply"])
    burned = int(summary["burn_address_balance"])
    assert int(summary["effective_supply"]) == total - burned
    for field in ("max_supply", "max_supply_anchor", "headroom"):
        assert summary.get(field) in (None, ""), summary
    total_supply = cluster.supply("total")["supply"]
    assert any(
        c["denom"] == "basecro" and int(c["amount"]) == total for c in total_supply
    )


def test_statesync(cluster):
    """
    - create a new node with statesync enabled
    - check it works
    """
    # wait the first snapshot to be created
    wait_for_block(cluster, 10)

    # add a statesync node
    i = cluster.create_node(moniker="statesync", statesync=True)
    cluster.supervisor.startProcess(f"{cluster.chain_id}-node{i}")

    # discovery_time is set to 5 seconds, add extra seconds for processing
    wait_for_block(cluster.cosmos_cli(i), 10)
    print("successfully syncing")
