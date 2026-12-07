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


def fit(train_rows, cal_rows, cal_start, test_start):
    support = [r for r in available(train_rows, "net", cal_start) if r["entryGate"]]
    xs = matrix(support)
    bounds = {}
    if len(support) >= 4:
        for i, name in enumerate(FEATURES):
            values = xs[:, i]
            known = values[np.isfinite(values)]
            if len(known) >= 4:
                bounds[name] = [float(known.min()), float(known.max())]
    model = {"features": list(FEATURES), "heads": {}, "eligibleTraining":len(support), "inferenceFrom":test_start,
             "coverage": bounds}
    for name in ("risk", "alpha", "exit"):
        target = "net" if name == "exit" else name
        train = available(train_rows, target, cal_start)
        cal = available(cal_rows, target, test_start)
        head = {"train": len(train), "calibration": len(cal), "state": "INSUFFICIENT"}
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
    return model


def raw_prob(name, head, x):
    if name == "risk":
        b = xgb.Booster(params={"nthread": 1})
        b.load_model(bytearray(json.dumps(head["model"]).encode()))
        return b.predict(xgb.DMatrix(x, nthread=1))
    return lgb.Booster(model_str=head["model"]).predict(x, num_threads=1)


def predictions(model, rows):
    if not rows:
        return []
    x = matrix(rows)
    result = [dict(risk=None, alpha=None, mean=None, p10=None, p50=None) for _ in rows]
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
    for r, p in zip(rows,result):
        if not r["verified"] or r["shield"] != "PASS":
            reason = "AR_SHIELD_BLOCK"
        elif not r["entryGate"]:
            reason = "ENTRY_GATE"
        elif not calibrated or p["mean"] is None:
            reason = "CALIBRATION_INCOMPLETE"
        elif not model["coverage"] or any(
                r["features"].get(k) is None or not lo <= r["features"][k] <= hi
                for k,(lo,hi) in model["coverage"].items()):
            reason = "OUTSIDE_TRAINING_SUPPORT"
        elif p["risk"] > .01 or p["alpha"] < .75 or p["mean"] < .01 or p["p10"] < -.02:
            reason = "RISK_OR_EDGE"
        else:
            reason = "QUALIFIED"
        p.update(action="BLOCK" if reason=="AR_SHIELD_BLOCK" else "BUY" if reason=="QUALIFIED" else "WAIT", reason=reason)
    return result
