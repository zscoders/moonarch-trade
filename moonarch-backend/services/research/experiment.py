"""Expanding chronological evaluation. The final model is frozen before holdout."""
from collections import Counter
from math import floor
from replay import dataset, seconds, stamp, simulate, HOLD, TICK
from models import PEER_WINDOW, fit, predictions


def diagnostics(rows, pred, model):
    scores = {}
    for key in ("alpha", "risk"):
        pairs = [(p[key],r[key]) for r,p in zip(rows,pred) if r[key] is not None and p[key] is not None]
        if not pairs:
            scores[key] = {"n": 0, "brier": None, "ece": None}
            continue
        n = len(pairs)
        brier = sum((p-y)**2 for p,y in pairs)/n
        bins = [[] for _ in range(5)]
        for p,y in pairs:
            bins[min(4, floor(p*5))].append(p-y)
        scores[key] = dict(n=n, brier=brier, ece=sum(abs(sum(b)) for b in bins)/n,
                           calibrated=model["heads"][key]["state"]=="CALIBRATED")
    exits = [(p,r["net"]/1e6) for r,p in zip(rows,pred) if r["net"] is not None and p["mean"] is not None]
    scores["exit"] = dict(n=len(exits), mae=sum(abs(y-p["mean"]) for p,y in exits)/len(exits) if exits else None)
    return scores


def head_summary(model):
    return {k:{field:v for field,v in head.items() if field in
               ("train","calibration","state","positives","calibrationPositives",
                "riskSplit","recentCalibration","recentPositives","fitBefore")} for k,head in model["heads"].items()}


def compare(rows, pred):
    return {name:simulate(rows,acts,loss_cooldown=900 if name=="AR-S2" else None) for name,acts in {
        "AR-S1":[r["s1"] for r in rows],
        "AR-S2":[p["action"]=="BUY" for p in pred],
        "Momentum":[r["features"].get("momentum_m5", 0)>0 for r in rows],
        "Wait":[False]*len(rows)
    }.items()}


def model_decisions(rows, pred):
    buys = [r for r, p in zip(rows, pred, strict=True) if p["action"] == "BUY"]
    net = [r["net"] for r in buys if r["net"] is not None]
    return dict(buy=len(buys), resolved=len(net), censored=len(buys)-len(net),
                meanNet=sum(net)/len(net)/1e6 if net else None,
                reasons=dict(Counter(p["reason"] for r,p in zip(rows,pred) if r["entryGate"])))


def entry_coverage(rows, cutoff):
    eligible = [r for r in rows if r["verified"] and r["entryGate"]
                and (r["shield"] == "PASS" or r.get("simulationEligible"))]
    complete = 0
    for row in eligible:
        path = row["path"]
        if not row["quantity"] or len(path) != HOLD // TICK:
            continue
        seen = set()
        for sample in path:
            k = sample["tick"]
            at = seconds(sample["at"])
            due = row["start"] + k * TICK
            if (k < 1 or k > HOLD // TICK or k in seen or sample["issue"] or
                    not sample["proceeds"] or not (due <= at < due + TICK and at <= cutoff)):
                break
            seen.add(k)
        else:
            complete += 1
    return len(eligible), complete


def evaluate(records, risk_history=(), *, entry_reference_trial=False):
    rows = dataset(records)
    history = dataset(risk_history)
    observed = [seconds(p["at"]) for r in rows for p in r["path"]]
    # Coverage starts with the first observed research lane. Earlier screens
    # remain in the manifest and coverage counts. The end allows all 12 ticks.
    start = min(observed, default=0)-TICK
    latest = max(observed+[r["start"] for r in rows], default=0)
    end = latest-HOLD-TICK
    cohort = [r for r in rows if start <= r["start"] <= end]
    counts = Counter(r["outcome"] for r in rows)
    report = dict(status="COLLECTING", screens=len(rows), mints=len({r["mint"] for r in rows}),
                  passed=sum(r["shield"]=="PASS" and r["verified"] for r in rows),
                  labels=sum(r["alpha"] is not None for r in rows), outcomes=dict(counts),
                  quotes=len(observed), mature=len(cohort), folds=[], heads={}, metrics=None, validation=None)
    last_model = None
    if end <= start or not observed:
        return report, last_model
    # Boundaries depend only on time and lane availability, never on outcomes.
    boundaries = [start+(end-start)*fraction for fraction in (.40,.60,.80,1.)]
    for i,(left,right) in enumerate(zip(boundaries,boundaries[1:])):
        cal_start = start + (left-start)*.7
        train = [r for r in cohort if r["start"] < cal_start]
        cal = [r for r in cohort if cal_start <= r["start"] < left]
        test = [r for r in cohort if left <= r["start"] < right or (i==2 and r["start"]==right)]
        # A late validation entry can cross the partition boundary. Retain the
        # opportunity, but censor each outcome still unknown at the boundary.
        if i < 2:
            test = [dict(r) for r in test]
            for r in test:
                if r["end"] is not None and r["end"] >= right:
                    r.update(alpha=None, net=None, end=None, outcome="CENSORED")
                if r["risk_end"] is not None and r["risk_end"] >= right:
                    r.update(risk=None, risk_end=None)
        model = fit(train,cal,cal_start,left,history)
        if entry_reference_trial:
            model["useEntryReferenceTrial"] = True
        prior = [r for r in rows if r["start"] < left]
        pred = predictions(model, test, context=prior[-PEER_WINDOW:])
        scores = diagnostics(test,pred,model)
        eligible, full_exit = entry_coverage(test, latest if i == 2 else right)
        record = dict(name="Holdout" if i==2 else f"Fold {i+1}", start=stamp(left), end=stamp(right),
                      fitBefore=stamp(cal_start), test=len(test), eligible=eligible, eligibleFullExits=full_exit,
                      labeled=sum(r["alpha"] is not None for r in test),
                      heads=head_summary(model), metrics=compare(test,pred), validation=scores,
                      modelDecisions=model_decisions(test,pred))
        report["folds"].append(record)
        if i==2:
            last_model = model
            report.update(heads=record["heads"],metrics=record["metrics"],validation=scores)
            if test and any(h["state"]!="INSUFFICIENT" for h in report["heads"].values()):
                report["status"] = "EVALUATED" if all(report["heads"][k]["state"]=="CALIBRATED" for k in ("risk","alpha")) else "LIMITED_CALIBRATION"
    return report,last_model
