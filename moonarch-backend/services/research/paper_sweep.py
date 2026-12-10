"""Read-only AR-S2 filter experiments on a frozen one-USDC quote archive.

Never activates a checkpoint or changes a paper/live account. The chronological
validation prefix selects a candidate; the untouched suffix reports its result.
"""
import argparse
from copy import deepcopy
import hashlib
import importlib.util
import json
from pathlib import Path

import numpy as np
import models
from replay import dataset, simulate, seconds, stamp, HOLD, TICK, EMBARGO, NOTIONAL, FEE


def refit(rows, start, end, impact):
    # Each fit gets its own parameter namespace. Production scorer defaults are
    # never modified, including when multiple experiments share this process.
    spec = importlib.util.spec_from_file_location("paper_sweep_fit", models.__file__)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    module.ENTRY_IMPACT_BPS = impact
    module.PROBE_LIMITS = dict(maxImpactBps=impact, roundTripCostBps=150)
    calibration = start + (end-start)*.7
    train = [r for r in rows if r["start"] < calibration]
    cal = [r for r in rows if calibration <= r["start"] < end]
    return module.fit(train, cal, calibration, end)


def trial_actions(model, rows, pred, risk_limit=.01, slack=0):
    """Stress only the existing bounded PAPER trial, preserving hard gates.

    A relaxed risk or rank limit is a counterfactual, not a calibrated claim.
    Early-pool support, mint/pool gates, quote caps and model support still apply.
    """
    actions = [p["action"] == "BUY" for p in pred]
    trial = model.get("paperTrial", {})
    for i, (row, p) in enumerate(zip(rows, pred, strict=True)):
        if (p["reason"] != "RISK_OR_EDGE" or row.get("earlyPool")
                or not row["verified"] or not row["entryGate"]
                or not (row["shield"] == "PASS" or row.get("simulationEligible"))
                or p["risk"] is None or p["risk"] > risk_limit
                or not models.inside(row["features"], trial.get("bounds"))
                or "trialMedianNet" not in p):
            continue
        peers = {}
        for prior, score in zip(rows[max(0,i-trial.get("peerWindow",0)):i],
                                pred[max(0,i-trial.get("peerWindow",0)):i], strict=True):
            if (prior["mint"] != row["mint"] and prior["verified"] and prior["entryGate"]
                    and (prior["shield"] == "PASS" or prior.get("simulationEligible"))
                    and score["risk"] is not None and score["risk"] <= risk_limit
                    and models.inside(prior["features"], trial["bounds"])):
                peers[prior["mint"]] = score["trialMedianNet"]
        # The pinned cutoff already includes any causally available entry
        # reference fallback. A peer window can replace it, never future scores.
        cutoff = float(np.median(list(peers.values()))) if len(peers) >= 3 else p["trialCutoff"]
        actions[i] = p["trialMedianNet"] >= cutoff-slack
    return actions


def score(rows, actions, start, end):
    selected = [(r,a) for r,a in zip(rows,actions,strict=True) if start <= r["start"] < end]
    part, acts = zip(*selected) if selected else ([], [])
    metrics = simulate(part, acts, loss_cooldown=900)
    hours = (end-start)/3600
    signals = [r for r,a in selected if a]
    resolved = [r for r in signals if r["net"] is not None]
    metrics.update(hours=hours, tradesPerHour=metrics["trades"]/hours if hours else None,
                   buySignals=len(signals), resolvedSignals=len(resolved),
                   censoredSignals=len(signals)-len(resolved),
                   eligible=sum(r["entryGate"] for r in part),
                   candidateMints=len({r["mint"] for r in signals}))
    return metrics


def select_candidate(variants):
    baseline = next(v for v in variants if v["name"] == "pinned")
    candidates = [v for v in variants if v["name"]!="pinned" and
                  1 <= v["validation"]["tradesPerHour"] <= 5 and
                  v["validation"]["realized"] > max(0,baseline["validation"]["realized"]) and
                  not v["validation"]["unresolved"]]
    winner = max(candidates,key=lambda v:v["validation"]["realized"],default=None)
    accepted = bool(winner and 1 <= winner["holdout"]["tradesPerHour"] <= 5
                    and winner["holdout"]["realized"] > max(0,baseline["holdout"]["realized"])
                    and not winner["holdout"]["unresolved"])
    return winner["name"] if winner else None, accepted


def sweep(bundle):
    rows = dataset(deepcopy(bundle["rows"]))
    pinned = bundle["checkpoint"]["artifact"]
    # Every outcome used in validation must mature before holdout. Its labels
    # may not use later data, even if that data is present in the export.
    start = max(rows[0]["start"], pinned.get("inferenceFrom", 0))
    end = max([r["start"] for r in rows] + [seconds(p["at"]) for r in rows for p in r["path"]])-HOLD-TICK
    if end <= start:
        raise ValueError("No mature evaluation window")
    fit_end = start+(end-start)*.4
    holdout = start+(end-start)*.7
    validation_rows = deepcopy(rows)
    for r in validation_rows:
        if r["end"] is not None and r["end"]+EMBARGO >= holdout:
            r.update(net=None, end=None)
    artifacts = {"pinned": pinned}
    for cap in (50,75,100):
        artifacts[f"refit_impact_{cap}"] = refit(rows,start,fit_end,cap)
    variants = []
    for name, model in artifacts.items():
        pred = models.predictions(model,rows)
        if trial_actions(model,rows,pred) != [p["action"]=="BUY" for p in pred]:
            raise ValueError("Default trial replay differs from the original scorer")
        for risk, slack in ((.01,0),(.05,0),(.15,0),(.01,.001),(.01,.003),(.15,.003)):
            label = name if (risk,slack)==(.01,0) else f"{name}_risk{risk:g}_slack{slack:g}"
            actions = [p["action"]=="BUY" for p in pred] if (risk,slack)==(.01,0) else trial_actions(model,rows,pred,risk,slack)
            variants.append(dict(name=label, maxImpactBps=model.get("maxEntryImpactBps"),
                                 riskLimit=risk, rankSlackUsdc=slack,
                                 heads={k:v["state"] for k,v in model["heads"].items()},
                                 validation=score(validation_rows,actions,fit_end,holdout),
                                 holdout=score(rows,actions,holdout,end),
                                 holdoutAtExistingImpactCap=score(rows,
                                     [a and 0 <= r["features"].get("maxImpactBps",float("inf")) <= 50
                                      for r,a in zip(rows,actions,strict=True)],holdout,end)))
    # Eligibility depends only on validation. Reading holdout results cannot
    # pick a different winner or turn an unsuccessful experiment into a release.
    winner, accepted = select_candidate(variants)
    canonical = json.dumps(bundle,sort_keys=True,separators=(",",":"),allow_nan=False).encode()
    return dict(schema="ar-s2-paper-filter-sweep/1",datasetSha256=hashlib.sha256(canonical).hexdigest(),
                watermarks=bundle["header"], checkpoint=bundle["checkpoint"]["runId"],
                screens=len(rows), start=stamp(start), fitBefore=stamp(fit_end),
                holdoutFrom=stamp(holdout), end=stamp(end),
                notionalUsdc=NOTIONAL/1e6, feePerSideUsdc=FEE/1e6,horizonSeconds=HOLD,
                productionEquivalent=False, variants=variants,
                validationWinner=winner,
                passedFrequencyAndNetHoldout=accepted,
                activation="NONE",limits=["Quote replay, not guaranteed fills",
                    "One-USDC 180-second archive; not the current five-USDC adaptive 90-minute exit",
                    "Higher-impact scenarios assume PAPER execution caps also change; the current Go entry cap remains 50 bps",
                    "Short chronological holdout; no guarantee of 1–5 trades in every hour"])


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("bundle",type=Path)
    parser.add_argument("--output",required=True,type=Path)
    args=parser.parse_args()
    report=sweep(json.loads(args.bundle.read_text()))
    args.output.write_text(json.dumps(report,indent=2,allow_nan=False)+"\n")
    print(json.dumps({k:report[k] for k in ("screens","validationWinner","passedFrequencyAndNetHoldout","activation")}))


if __name__=="__main__":
    main()
