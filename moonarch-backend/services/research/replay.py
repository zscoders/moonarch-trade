"""Point-in-time replay labels and the shared micro-policy portfolio simulator."""
from collections import Counter, defaultdict
from datetime import datetime, timezone
from math import ceil

NOTIONAL = 1_000_000
FEE = 1_000
HOLD = 180
TICK = 15
EMBARGO = 15
FEATURES = (
    "maxImpactBps", "roundTripCostBps", "liquidityUsd", "marketCap",
    "organicBuyPct1h", "organicVolumePct1h", "netVolumeFlow1h",
    "countImbalance5m", "momentum_m5", "momentum_h1", "organicScore",
    "top10ObservedPct", "creatorObservedPct", "clusterHhiObserved",
    "controlClusters", "holderCoveragePct", "liquidityChangePct",
)
MOMENTUM_CONTEXT = ("momentum_h24", "txnShare5mOf1h")


def seconds(value):
    return datetime.fromisoformat(value.replace("Z", "+00:00")).timestamp()


def stamp(value):
    return datetime.fromtimestamp(value, timezone.utc).isoformat()


def dataset(records):
    pools = defaultdict(list)
    for row in records:
        row["start"] = seconds(row["at"])
        pools[row["pool"]].append(row)
    for group in pools.values():
        next_block = next_simulation_block = float("inf")
        for row in sorted(group, key=lambda r: (r["start"], r["id"]), reverse=True):
            label(row, next_simulation_block if row.get("simulationEligible") else next_block)
            if not row.get("simulationScreen", row["shield"] == "PASS"):
                next_simulation_block = row["start"]
            if row["shield"] != "PASS":
                next_block = row["start"]
    return sorted(records, key=lambda r: (r["start"], r["id"]))


def label(row, blocked_at):
    start = row["start"]
    row.update(alpha=None, risk=None, net=None, end=None, risk_end=None, outcome="CENSORED")
    if not row["verified"] or not row["quantity"]:
        return
    ticks = {p["tick"]: p for p in row["path"]}
    complete = True
    continuous = True
    for tick in range(1, 13):
        p = ticks.get(tick)
        if p is None:
            continuous = complete = False
            continue
        at = seconds(p["at"])
        if not (start + tick*TICK - 0.000001 <= at < start + (tick+1)*TICK + 0.000001):
            continuous = complete = False
            continue
        no_route = p["issue"] == "NO_ROUTE"
        if p["issue"] or not p["proceeds"]:
            if no_route and row["risk"] is None:
                row.update(risk=1, risk_end=at)
            if no_route and continuous and row["end"] is None:
                row.update(alpha=0, outcome="STRANDED", end=at)
            continuous = complete = False
            continue
        net = int(p["proceeds"]) - NOTIONAL - 2*FEE
        if net <= -NOTIONAL//2 and row["risk"] is None:
            row.update(risk=1, risk_end=at)
        if continuous and row["end"] is None:
            reason = None
            if (row["shield"] == "PASS" or row.get("simulationEligible")) and start < blocked_at <= at:
                reason = "SECURITY_GATE"
            elif net <= -20_020:
                reason = "STOP_LOSS"
            elif net >= 30_030:
                reason = "TAKE_PROFIT"
            elif tick == 12:
                reason = "TIME_LIMIT"
            if reason:
                row.update(alpha=int(reason == "TAKE_PROFIT"), net=net, outcome=reason, end=at)
        if tick == 12 and complete and row["risk"] is None:
            row.update(risk=0, risk_end=at)


def simulate(rows, actions, loss_cooldown=None):
    cash, reserve, fees = 8_000_000, 20_000_000, 2_000_000
    peak = 30_000_000
    worst_dd = 0.
    streak = 0
    realized_high = 0
    busy_until = 0
    signals = set()
    trades = []
    unresolved = 0
    by_day = Counter()
    for row, buy in zip(rows, actions, strict=True):
        if not buy or not row["entryGate"] or row["start"] < busy_until:
            continue
        day = row["at"][:10]
        nav = cash + fees + reserve
        key = (row["pool"], row["signal"])
        if (key in signals or not row["signal"] or cash < NOTIONAL or fees < 2*FEE
                or NOTIONAL > nav//20 or nav <= peak-peak//10
                or (streak >= 3 and (loss_cooldown is None or row["start"] < busy_until + loss_cooldown))
                or -by_day[day] >= (nav-by_day[day])*3//100):
            continue
        signals.add(key)
        if row["net"] is None:
            unresolved += 1
            break
        net = row["net"]
        busy_until = row["end"]
        gain = max(0, nav-30_000_000+net-realized_high)
        reserve += gain//5
        fees += gain//10 - 2*FEE
        cash += net + 2*FEE - gain//5 - gain//10
        new_nav = nav+net
        realized_high = max(realized_high, new_nav-30_000_000)
        peak = max(peak, new_nav)
        worst_dd = max(worst_dd, 100*(peak-new_nav)/peak)
        by_day[stamp(row["end"])[:10]] += net
        streak = streak+1 if net < 0 else 0
        trades.append(net)
    n = len(trades)
    gains = sum(x for x in trades if x > 0)
    losses = -sum(x for x in trades if x < 0)
    tail = sorted(trades)[:max(1, ceil(n*.05))]
    return dict(trades=n, unresolved=unresolved, realized=sum(trades)/1e6,
                endingNav=None if unresolved else (cash+fees+reserve)/1e6,
                winRate=sum(x > 0 for x in trades)/n if n else None,
                expectancy=sum(trades)/1e6/n if n else None,
                profitFactor=gains/losses if losses else None,
                closedDrawdownPct=worst_dd if n else None,
                cvar05=sum(tail)/1e6/len(tail) if tail else None)
