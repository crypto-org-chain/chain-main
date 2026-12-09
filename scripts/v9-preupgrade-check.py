#!/usr/bin/env python3
"""Read-only mainnet checks before the v9 upgrade (ADR 008, Test Cases §7).

Usage: scripts/v9-preupgrade-check.py https://rest.mainnet.example [--min-runway-days N]

Queries a v8 node's REST API and exits non-zero if any check fails.
"""

import argparse
import json
import sys
import urllib.error
import urllib.request
from datetime import datetime, timedelta, timezone

DENOM = "basecro"
RESERVE = "cro198pra975lcj526974r80fflr6retphnl3l7f4h"
RESERVE_BURN = "cro1wxn64ln0pal39wvncaxlryaeqsxp56awgkn79t"
BURN_ADDRESS = "cro1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqtcgxmv"
PERIODIC = "/cosmos.vesting.v1beta1.PeriodicVestingAccount"
TOTAL_TO_BURN = 5_000_000_000_000_000_000
EXPECTED_LOCKED = 4_550_000_000_000_000_014
EXPECTED_PREFUND = TOTAL_TO_BURN - EXPECTED_LOCKED
UPGRADE_HEIGHT = 33_820_000
TRANCHE_21 = datetime(2026, 12, 16, 21, 3, 57, tzinfo=timezone.utc)
TRANCHE_22 = datetime(2027, 1, 16, 7, 3, 57, tzinfo=timezone.utc)
BLOCK_SAMPLES = (10_000, 1_000, 100)

failures = []
warnings = []


def get(base, path):
    req = urllib.request.Request(
        base.rstrip("/") + path, headers={"User-Agent": "v9-preupgrade-check"}
    )
    with urllib.request.urlopen(req, timeout=30) as rsp:
        return json.load(rsp)


def check(ok, msg):
    print(("ok    " if ok else "FAIL  ") + msg)
    if not ok:
        failures.append(msg)


def warn(msg):
    print("WARN  " + msg)
    warnings.append(msg)


def parse_time(s):
    # CometBFT prints nanoseconds; datetime takes microseconds.
    s = s.rstrip("Z")
    if "." in s:
        head, frac = s.split(".")
        # Python before 3.11 only parses 3 or 6 fractional digits.
        s = f"{head}.{frac[:6].ljust(6, '0')}"
    return datetime.fromisoformat(s).replace(tzinfo=timezone.utc)


def balance(base, addr):
    path = f"/cosmos/bank/v1beta1/balances/{addr}/by_denom?denom={DENOM}"
    return int(get(base, path)["balance"]["amount"])


def block(base, height=None):
    path = "/cosmos/base/tendermint/v1beta1/blocks/" + (
        str(height) if height else "latest"
    )
    header = get(base, path)["block"]["header"]
    return int(header["height"]), parse_time(header["time"])


def locked_at(account, when):
    """Locked coins of a periodic vesting account at `when`, as bank computes them."""
    base_vesting = account["base_vesting_account"]
    original = sum(
        int(c["amount"])
        for c in base_vesting["original_vesting"]
        if c["denom"] == DENOM
    )
    delegated = sum(
        int(c["amount"])
        for c in base_vesting["delegated_vesting"]
        if c["denom"] == DENOM
    )
    t = int(account["start_time"])
    vested = 0
    for period in account["vesting_periods"]:
        t += int(period["length"])
        if t > when.timestamp():
            break
        vested += sum(int(c["amount"]) for c in period["amount"] if c["denom"] == DENOM)
    return max(0, original - vested - delegated)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("rest", help="REST endpoint of a mainnet v8 node")
    parser.add_argument("--upgrade-height", type=int, default=UPGRADE_HEIGHT)
    parser.add_argument("--min-runway-days", type=int, default=30)
    args = parser.parse_args()
    base = args.rest

    # upgrade time from the recent average block time; older blocks may be pruned
    height, now = block(base)
    check(height < args.upgrade_height, f"height {height} is before the upgrade")
    eta = None
    for sample in BLOCK_SAMPLES:
        try:
            past_height, past = block(base, height - sample)
        except (urllib.error.URLError, KeyError, ValueError) as e:
            print(f"warn  block {height - sample} unavailable ({e}), trying fewer")
            continue
        block_secs = (now - past).total_seconds() / (height - past_height)
        eta = now + timedelta(seconds=block_secs * (args.upgrade_height - height))
        print(
            f"info  height {height}, {block_secs:.3f}s per block over {sample} "
            f"blocks, upgrade ETA {eta}"
        )
        break
    if eta is None:
        print(
            "WARN  no past block available to estimate block time: "
            "skipping the tranche timing and locked-amount checks"
        )
    else:
        check(
            TRANCHE_21 < eta < TRANCHE_22,
            f"upgrade ETA {eta} falls after tranche #21 ({TRANCHE_21}) "
            f"and before tranche #22 ({TRANCHE_22})",
        )

    # the reserve: type, delegations, balance and locked amount
    account = get(base, f"/cosmos/auth/v1beta1/accounts/{RESERVE}")["account"]
    check(account["@type"] == PERIODIC, f"reserve is a {account['@type']}")
    delegations = get(base, f"/cosmos/staking/v1beta1/delegations/{RESERVE}")
    check(
        not delegations["delegation_responses"],
        f"reserve has no delegations ({len(delegations['delegation_responses'])})",
    )
    unbondings = get(
        base, f"/cosmos/staking/v1beta1/delegators/{RESERVE}/unbonding_delegations"
    )
    check(
        not unbondings["unbonding_responses"],
        f"reserve has no unbondings ({len(unbondings['unbonding_responses'])})",
    )
    reserve_balance = balance(base, RESERVE)
    print(f"info  reserve balance {reserve_balance}")
    if account["@type"] == PERIODIC and eta is not None:
        locked = locked_at(account, eta)
        check(
            locked == EXPECTED_LOCKED,
            f"reserve locked at the upgrade ETA {locked}, expected {EXPECTED_LOCKED}",
        )
        check(reserve_balance >= locked, "reserve balance covers its locked coins")

    # the escrow address: prefunded amount and account state
    escrow_balance = balance(base, RESERVE_BURN)
    diff = escrow_balance - EXPECTED_PREFUND
    held = f"reserve_burn address holds {escrow_balance}, expected {EXPECTED_PREFUND}"
    if diff > 0:
        # Anyone can send to this keyless address, so an excess cannot be undone;
        # the upgrade escrows it and it is never burned.
        warn(f"{held}; {diff:+d} too much: the excess stays in the escrow, unburned")
    else:
        note = (
            f"; {diff:+d}: the escrow is short and the last burns will be partial"
            if diff < 0
            else ""
        )
        check(diff == 0, f"{held}{note}")
    try:
        escrow = get(base, f"/cosmos/auth/v1beta1/accounts/{RESERVE_BURN}")["account"]
        escrow_type = escrow["@type"]
    except urllib.error.HTTPError as e:
        escrow_type = f"none ({e.code})"
    msg = f"reserve_burn address account is {escrow_type}"
    if escrow_type == "/cosmos.auth.v1beta1.BaseAccount" or escrow_type.startswith(
        "none"
    ):
        check(True, msg)
    else:
        # Anyone can create e.g. a vesting account here and it cannot be undone;
        # the handler converts any account type into the module account.
        warn(f"{msg}; the upgrade converts it into the reserve_burn module account")

    # the burn address is the only one subtracted from effective supply
    burned = get(base, "/chainmain/inflation/v1/params")["params"]["burned_addresses"]
    check(burned == [BURN_ADDRESS], f"inflation burned_addresses is {burned}")

    # rewards pool runway at the target rate, ignoring fees and bonuses
    params = get(base, "/chainmain/tieredrewards/v1/params")["params"]
    rate = float(params["target_base_rewards_rate"])
    pool = sum(
        int(c["amount"])
        for c in get(base, "/chainmain/tieredrewards/v1/rewards_pool_balances")[
            "balances"
        ]
        if c["denom"] == DENOM
    )
    bonded = int(get(base, "/cosmos/staking/v1beta1/pool")["pool"]["bonded_tokens"])
    per_day = bonded * rate / 365
    runway = pool / per_day if per_day else float("inf")
    check(
        runway >= args.min_runway_days,
        f"rewards pool {pool} lasts {runway:.1f} days at {rate:.2%} "
        f"(minimum {args.min_runway_days}); bonus claims make it shorter",
    )

    if failures:
        print(f"\n{len(failures)} check(s) failed")
        sys.exit(1)
    if warnings:
        print(f"\nall checks passed with {len(warnings)} warning(s)")
        return
    print("\nall checks passed")


if __name__ == "__main__":
    main()
