"""Measure exact-size quote coverage for a stated paper-growth/1 opening book."""
import argparse
import json
import subprocess
from datetime import datetime


USDC = 1_000_000
GROWTH_POLICY = "paper-growth/1"
GROWTH_TICKS = 360
TICK_SECONDS = 15


def entry_budget(equity, free_cash, active_cost, active_count):
    if min(equity, free_cash, active_cost, active_count) < 0:
        raise ValueError("Opening book amounts and active count must be nonnegative")
    slots = 6 if equity >= 100 * USDC else 1
    if active_count >= slots:
        return 0
    settled_profit = max(0, equity - 30 * USDC)
    remaining_risk = max(0, equity * 30 // 100 - active_cost)
    ticket = min(7_500_000, 5 * USDC + settled_profit // 10,
                 free_cash, remaining_risk // (slots - active_count))
    return ticket if ticket >= 5 * USDC else 0


def has_full_exit_path(row):
    if len(row["path"]) != GROWTH_TICKS:
        return False
    start = datetime.fromisoformat(row["at"].replace("Z", "+00:00"))
    seen = set()
    for sample in row["path"]:
        k = sample["tick"]
        if (not 1 <= k <= GROWTH_TICKS or k in seen or sample["issue"]
                or not sample["proceeds"] or int(sample["proceeds"]) <= 0):
            return False
        at = datetime.fromisoformat(sample["at"].replace("Z", "+00:00"))
        if not k*TICK_SECONDS <= (at-start).total_seconds() < (k+1)*TICK_SECONDS:
            return False
        seen.add(k)
    return True


def coverage(header, rows, equity, free_cash, active_cost, active_count):
    # ar-replay/1 only populates quantity from a valid USDC ExactIn buy of
    # 1,000,000 atomic units. Its path is checked against that precise quantity
    # by the Go exporter. Never resize an archived fill to another notional.
    if header["schema"] != "ar-replay/1":
        raise ValueError("Unknown replay notional and exit-quote contract")
    budget = entry_budget(equity, free_cash, active_cost, active_count)
    counts = dict(screens=0, verified=0, shieldPass=0, verifiedBuyProbes=0,
                  exactSizeBuyProbes=0, exactSizePass=0, exactSizePassWith90mPath=0)
    for row in rows:
        counts["screens"] += 1
        if not row["verified"]:
            continue
        counts["verified"] += 1
        passed = row["shield"] == "PASS"
        counts["shieldPass"] += passed
        if not row["quantity"] or int(row["quantity"]) <= 0:
            continue
        counts["verifiedBuyProbes"] += 1
        if budget != USDC:
            continue
        counts["exactSizeBuyProbes"] += 1
        if passed:
            counts["exactSizePass"] += 1
            counts["exactSizePassWith90mPath"] += has_full_exit_path(row)
    return dict(policy=GROWTH_POLICY, evidenceSchema=header["schema"],
                screenThrough=header["screenThrough"], quoteThrough=header["quoteThrough"],
                settledEquityUnits=equity, freeCashAfterPendingUnits=free_cash,
                activeEntryCostUnits=active_cost, activeCount=active_count,
                requiredEntryUnits=budget, archiveBuyUnits=USDC,
                requiredExitHorizonSeconds=GROWTH_TICKS*TICK_SECONDS,
                archiveExitHorizonSeconds=12*TICK_SECONDS, **counts)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--screens", required=True, type=int)
    parser.add_argument("--quotes", required=True, type=int)
    parser.add_argument("--settled-units", type=int, default=30*USDC)
    parser.add_argument("--free-cash-units", type=int, default=8*USDC)
    parser.add_argument("--active-cost-units", type=int, default=0)
    parser.add_argument("--active-count", type=int, default=0)
    args = parser.parse_args()
    if min(args.screens, args.quotes) < 0:
        parser.error("Both watermarks must be frozen")
    book = args.settled_units, args.free_cash_units, args.active_cost_units, args.active_count
    try:
        entry_budget(*book)
    except ValueError as exc:
        parser.error(str(exc))
    result = subprocess.run(["research-export", "-screens", str(args.screens), "-quotes", str(args.quotes)],
                            check=True, capture_output=True, timeout=130)
    records = (json.loads(line) for line in result.stdout.splitlines())
    print(json.dumps(coverage(next(records), records, *book), indent=2))


if __name__ == "__main__":
    main()
