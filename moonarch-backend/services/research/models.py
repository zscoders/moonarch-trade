"""Single-thread CPU candidate heads with disjoint, time-ordered calibration."""
import json
import numpy as np
import lightgbm as lgb
import xgboost as xgb
from sklearn.isotonic import IsotonicRegression
from replay import FEATURES, EMBARGO


def matrix(rows):
    return np.array([[row["features"].get(k, np.nan) for k in FEATURES] for row in rows], dtype=float)


def available(rows, key, before):
    end = "risk_end" if key == "risk" else "end"
    return [r for r in rows if r[key] is not None and r[end]+EMBARGO < before]


ENTRY_IMPACT_BPS = 50
PROBE_LIMITS = {"maxImpactBps": ENTRY_IMPACT_BPS, "roundTripCostBps": 150}
PEER_WINDOW = 64


def comparable_probe(row):
    features = row["features"]
    return (row["verified"] and bool(row["quantity"])
            and all(np.isfinite(features.get(k, np.nan)) and features[k] <= limit
                    for k, limit in PROBE_LIMITS.items())
            and features["maxImpactBps"] >= 0)


def inside(features, bounds):
    return bool(bounds) and all(features.get(k) is not None and lo <= features[k] <= hi
                                for k, (lo, hi) in bounds.items())


def risk_partition(train, cal, train_rows, cal_rows, cal_start, test_start, history):
    split = dict(riskSplit="standard", recentCalibration=len(cal),
                 recentPositives=sum(r["risk"] for r in cal), fitBefore=cal_start)
    if not history or not train_rows or all(len({r["risk"] for r in part}) == 2 for part in (train, cal)):
        return train, cal, split
    # One fixed earlier page supplies the fit. The entire subsequent prefix
    # calibrates that same booster. Both outcomes must mature before each cut.
    boundary = min(r["start"] for r in train_rows)
    earlier = available([r for r in history if r["start"] < boundary], "risk", boundary)
    prefix = available(train_rows + cal_rows, "risk", test_start)
    if all(len(part) >= 4 and len({r["risk"] for r in part}) == 2 for part in (earlier, prefix)):
        split.update(riskSplit="prior_page", fitBefore=boundary)
        return earlier, prefix, split
    return train, cal, split


def fit(train_rows, cal_rows, cal_start, test_start, risk_history=()):
    support = [r for r in available(train_rows, "net", cal_start) if r["entryGate"]
               and 0 <= r["features"].get("maxImpactBps", np.inf) <= ENTRY_IMPACT_BPS]
    xs = matrix(support)
    bounds = {}
    if len(support) >= 4:
        for i, name in enumerate(FEATURES):
            values = xs[:, i]
            known = values[np.isfinite(values)]
            if len(known) >= 4:
                bounds[name] = [float(known.min()), float(known.max())]
    model = {"features": list(FEATURES), "heads": {}, "eligibleTraining":len(support), "inferenceFrom":test_start,
             "coverage": bounds, "maxEntryImpactBps": ENTRY_IMPACT_BPS}
    for name in ("risk", "alpha", "exit"):
        target = "net" if name == "exit" else name
        train = available(train_rows, target, cal_start)
        cal = available(cal_rows, target, test_start)
        head = {}
        if name == "risk":
            train, cal, head = risk_partition(train, cal, train_rows, cal_rows, cal_start, test_start, risk_history)
            head["calibrationPositives"] = sum(r["risk"] for r in cal)
        head.update(train=len(train), calibration=len(cal), state="INSUFFICIENT")
        model["heads"][name] = head
        if len(train) < 4:
            continue
        x = matrix(train)
        y = np.array([r[target] for r in train])
        params = dict(learning_rate=.08, num_threads=1, num_leaves=5, max_depth=3,
                      min_data_in_leaf=2, min_data_in_bin=1, verbosity=-1,
                      feature_pre_filter=False, deterministic=True, force_col_wise=True, seed=41)
        if name == "exit":
            y = y / 1_000_000
            head["models"] = {}
            for key, objective, quantile in (("mean","regression",.5),("p10","quantile",.1),("p50","quantile",.5)):
                booster = lgb.train(dict(params, objective=objective, alpha=quantile),
                                    lgb.Dataset(x, label=y), num_boost_round=24)
                head["models"][key] = booster.model_to_string()
            head["state"] = "FITTED"
            continue
        head["positives"] = int(y.sum())
        if len(set(y)) < 2:
            head.update(state="ONE_CLASS", prior=float((y.sum()+1)/(len(y)+2)))
            continue
        if name == "risk":
            booster = xgb.train(dict(objective="binary:logistic", max_depth=2,
                                    eta=.1, nthread=1, seed=41, tree_method="hist"),
                                xgb.DMatrix(x, label=y, nthread=1), num_boost_round=20)
            head["model"] = json.loads(booster.save_raw(raw_format="json"))
        else:
            head["model"] = lgb.train(dict(params, objective="binary"), lgb.Dataset(x,label=y),
                                      num_boost_round=24).model_to_string()
        head["state"] = "UNCALIBRATED"
        if len(cal) >= 4 and len({r[target] for r in cal}) == 2:
            raw = raw_prob(name, head, matrix(cal))
            isotonic = IsotonicRegression(out_of_bounds="clip").fit(raw,[r[target] for r in cal])
            head.update(state="CALIBRATED", knots=isotonic.X_thresholds_.tolist(),
                        levels=isotonic.y_thresholds_.tolist())
    # Fit a virtual-trial reference on observed low-friction probes. They can
    # inform the model even when their original screen barred an actual entry.
    support = [r for r in available(train_rows, "net", cal_start) if comparable_probe(r)]
    if len(support) >= 20 and len({r["mint"] for r in support}) >= 3:
        bounds = {k: [min(r["features"][k] for r in support), max(r["features"][k] for r in support)]
                  for k in PROBE_LIMITS}
        reference = [r for r in cal_rows if r["start"] < test_start and comparable_probe(r)
                     and inside(r["features"], bounds)]
        if len(reference) >= 8:
            # Estimate the median net outcome in this execution-cost regime.
            # The general exit head also sees high-friction, often stopped probes.
            trial_params = dict(params, objective="regression_l1", num_leaves=4,
                                min_data_in_leaf=max(5, len(support)//12))
            booster = lgb.train(trial_params, lgb.Dataset(matrix(support),
                                label=[r["net"]/1e6 for r in support]), num_boost_round=24)
            scores = booster.predict(matrix(reference), num_threads=1)
            if np.ptp(scores) > 0:
                model["paperTrial"] = dict(probes=len(support), reference=len(reference), bounds=bounds, peerWindow=PEER_WINDOW,
                                           medianScore=float(np.median(scores)), model=booster.model_to_string())
    return model


def raw_prob(name, head, x):
    if name == "risk":
        b = xgb.Booster(params={"nthread": 1})
        b.load_model(bytearray(json.dumps(head["model"]).encode()))
        return b.predict(xgb.DMatrix(x, nthread=1))
    return lgb.Booster(model_str=head["model"]).predict(x, num_threads=1)


def predictions(model, rows, context=()):
    if not rows:
        return []
    context = list(context[-PEER_WINDOW:])
    rows = context + rows
    x = matrix(rows)
    result = [dict(risk=None, alpha=None, mean=None, p10=None, p50=None) for _ in rows]
    trial = model.get("paperTrial", {})
    if trial.get("model"):
        scores = lgb.Booster(model_str=trial["model"]).predict(x, num_threads=1)
        for out, score in zip(result, scores):
            out.update(trialMedianNet=float(score), trialCutoff=trial["medianScore"])
    for name, head in model["heads"].items():
        if name == "exit" and head.get("models"):
            for key, data in head["models"].items():
                vals = lgb.Booster(model_str=data).predict(x, num_threads=1)
                for out, v in zip(result, vals):
                    out[key] = float(v)
        elif "model" in head:
            vals = raw_prob(name,head,x)
            if head["state"] == "CALIBRATED":
                vals = np.interp(vals,head["knots"],head["levels"])
            for out, v in zip(result,vals):
                out[name] = float(v)
        elif "prior" in head:
            for out in result:
                out[name] = head["prior"]
    calibrated = all(model["heads"][k]["state"] == "CALIBRATED" for k in ("alpha","risk"))
    for index, (r, p) in enumerate(zip(rows,result)):
        if not r["verified"] or (r["shield"] != "PASS" and not r.get("simulationEligible")):
            reason = "AR_SHIELD_BLOCK"
        elif not r["entryGate"]:
            reason = "ENTRY_GATE"
        elif "maxEntryImpactBps" in model and not (0 <= r["features"].get("maxImpactBps", np.inf) <= model["maxEntryImpactBps"]):
            reason = "PRICE_IMPACT_UNVERIFIED_OR_HIGH"
        elif not calibrated or p["mean"] is None:
            reason = "CALIBRATION_INCOMPLETE"
        else:
            strict = inside(r["features"], model["coverage"])
            in_trial = inside(r["features"], trial.get("bounds"))
            trial_buy = False
            if in_trial and p["risk"] <= .01:
                if "trialMedianNet" in p:
                    # Compare with other executable mints the model had seen by
                    # this screen. Repeated screens of one mint get one vote.
                    window = trial.get("peerWindow", 0)
                    peers = {}
                    for j in range(max(0, index-window), index):
                        prior, score = rows[j], result[j]
                        if (prior["mint"] != r["mint"] and prior["entryGate"] and prior["verified"]
                                and (prior["shield"] == "PASS" or prior.get("simulationEligible"))
                                and score["risk"] <= .01 and inside(prior["features"], trial["bounds"])):
                            peers[prior["mint"]] = score["trialMedianNet"]
                    p["trialPeerMints"] = len(peers)
                    if len(peers) >= 3:
                        p["trialCutoff"] = float(np.median(list(peers.values())))
                    trial_buy = p["trialMedianNet"] >= p["trialCutoff"]
                else:
                    # Reproduce the first virtual-trial artifact on its own screens.
                    trial_buy = p["mean"] >= trial["medianScore"] and p["p50"] >= -.015
            if strict and p["risk"] <= .01 and p["alpha"] >= .75 and p["mean"] >= .01 and p["p10"] >= -.02:
                reason = "QUALIFIED"
            elif trial_buy:
                reason = "PAPER_MODEL_TRIAL"
            else:
                reason = "RISK_OR_EDGE" if strict or in_trial else "OUTSIDE_TRAINING_SUPPORT"
        p.update(action="BLOCK" if reason=="AR_SHIELD_BLOCK" else "BUY" if reason in ("QUALIFIED","PAPER_MODEL_TRIAL") else "WAIT", reason=reason)
    return result[len(context):]
