import copy
import os
import unittest
from threading import Event
from unittest.mock import MagicMock, patch
from experiment import evaluate, entry_coverage, model_decisions
from models import available, entry_reference, fit, predictions
from replay import dataset, simulate, stamp


def screen(i, start):
    regime = i % 4
    value = [1_120_000, 961_000, 490_000, 1_007_000][regime]
    return dict(id=i+1, pool=i%5, mint=str(i%5), symbol="TEST", at=stamp(start),
                features={"netVolumeFlow1h": [1, -.2, -1, .1][regime], "momentum_m5": regime, "maxImpactBps": 50},
                verified=True, shield="PASS", entryGate=True, signal=str(i), quantity="100", s1=regime!=3,
                path=[dict(tick=t, at=stamp(start+t*15+.2), issue="", proceeds=str(value)) for t in range(1,13)])


class ReplayTests(unittest.TestCase):
    def test_censored_and_stranded(self):
        first=screen(0, 1000)
        first["path"].pop(0)
        second=screen(1, 1500)
        second["path"][0].update(proceeds="", issue="NO_ROUTE")
        a,b=dataset([first,second])
        self.assertIsNone(a["alpha"])
        self.assertIsNone(a["risk"])
        self.assertEqual((b["alpha"],b["risk"],b["net"]),(0,1,None))
        perf=simulate([a,b],[True,True])
        self.assertEqual(perf["unresolved"],1)
        self.assertIsNone(perf["endingNav"])

    def test_same_capital_and_dedup(self):
        a,b=dataset([screen(0,1000),screen(4,1020)])
        b["pool"],b["signal"]=a["pool"],a["signal"]
        self.assertEqual(simulate([a,b],[True,True])["endingNav"],30.118)
        self.assertEqual(simulate([a,b],[False,False])["endingNav"],30.)
        self.assertEqual(len(available([a],"alpha",a["end"]+15)),0)

    def test_walk_forward_and_frozen_holdout(self):
        rows=[screen(i,20000+30*i) for i in range(160)]
        report,model=evaluate(copy.deepcopy(rows))
        self.assertEqual(report["status"],"EVALUATED")
        self.assertEqual(len(report["folds"]),3)
        self.assertGreater(report["metrics"]["AR-S2"]["trades"],0)
        self.assertGreater(report["validation"]["alpha"]["n"],0)
        self.assertEqual(report["metrics"]["Wait"]["trades"],0)
        before=report["folds"][-1]["start"]
        for r in rows:
            if r["at"]>=before:
                for quote in r["path"]:
                    quote["proceeds"]="100000"
        _,altered=evaluate(rows)
        self.assertEqual(model,altered)
        blocked=screen(0,30000)
        blocked["shield"]="BLOCK"
        self.assertEqual(predictions(model,[blocked])[0]["action"],"BLOCK")

    def test_entry_coverage_requires_verified_full_path_before_cutoff(self):
        row = dataset([screen(1, 1000)])[0]
        self.assertEqual(entry_coverage([row], 1195), (1, 1))
        self.assertEqual(entry_coverage([row], 1180), (1, 0))
        row["path"][-1]["tick"] = 11
        self.assertEqual(entry_coverage([row], 1195), (1, 0))
        row["shield"] = "BLOCK"
        self.assertEqual(entry_coverage([row], 1195), (0, 0))
        row["simulationEligible"] = True
        self.assertEqual(entry_coverage([row], 1195), (1, 0))
        row["verified"] = False
        self.assertEqual(entry_coverage([row], 1195), (0, 0))

    def test_missing_evidence(self):
        r=screen(0, 1000)
        r["verified"]=False
        self.assertIsNone(dataset([r])[0]["net"])
        report,model=evaluate([])
        self.assertEqual(report["status"],"COLLECTING")
        self.assertIsNone(model)

    def test_single_class_risk_uses_disjoint_history_and_keeps_censored_rows_out(self):
        rows = dataset([screen(i, 1000+250*i) for i in range(80)])
        history, train, cal, test = rows[:24], rows[24:48], rows[48:64], rows[64:]
        boundary, cal_start, test_start = train[0]["start"], cal[0]["start"], test[0]["start"]
        for row in cal:
            row["risk"] = 0
        cal[0]["risk"] = None
        cal[-1].update(risk=1, risk_end=test_start-15)
        history[-1]["risk_end"] = boundary-15
        baseline = fit(train, cal, cal_start, test_start)
        fixed = fit(train, cal, cal_start, test_start, history)
        risk = fixed["heads"]["risk"]
        self.assertEqual(baseline["heads"]["risk"]["state"], "UNCALIBRATED")
        self.assertEqual((risk["state"],risk["riskSplit"],risk["fitBefore"]), ("CALIBRATED","prior_page",boundary))
        self.assertEqual((risk["train"],risk["calibration"],risk["calibrationPositives"]), (23,38,6))
        self.assertEqual((risk["recentCalibration"],risk["recentPositives"]), (14,0))
        self.assertEqual(baseline["heads"]["alpha"], fixed["heads"]["alpha"])
        self.assertEqual(baseline["heads"]["exit"], fixed["heads"]["exit"])
        for r in history:
            r["risk"] = 0
        self.assertEqual(fit(train,cal,cal_start,test_start,history)["heads"]["risk"]["state"], "UNCALIBRATED")

    def test_trial_learns_from_prior_probes_and_only_executes_eligible_screens(self):
        rows = dataset([screen(i, 20_000 + 250*i) for i in range(96)])
        for r in rows:
            r["entryGate"] = False
            r["features"].update(maxImpactBps=50, roundTripCostBps=80)
        model = fit(rows[:60], rows[60:80], rows[60]["start"], rows[80]["start"])
        self.assertEqual(model["eligibleTraining"], 0)
        self.assertEqual(model["paperTrial"]["probes"], 60)
        test = rows[80:]
        self.assertTrue(all(p["action"] == "WAIT" for p in predictions(model, test)))
        for r in test:
            r["entryGate"] = True
        results = predictions(model, test)
        self.assertEqual({p["action"] for p in results}, {"BUY", "WAIT"})
        self.assertTrue(all(p["reason"] == "PAPER_MODEL_TRIAL" for p in results if p["action"] == "BUY"))
        self.assertEqual(results[0]["action"], "BUY")
        test[0]["features"]["maxImpactBps"] = 50.001
        self.assertEqual(predictions(model,test[:1])[0]["action"], "WAIT")
        test[0]["features"]["maxImpactBps"] = 50
        self.assertEqual(results[-1], predictions(model, test[-1:], context=test[:-1])[0])
        self.assertGreaterEqual(results[-1]["trialPeerMints"], 3)
        for r in test[1:]:
            r["features"]["momentum_m5"] = -900
        self.assertEqual(results[0], predictions(model, test)[0])
        test[0]["net"] = None
        stats = model_decisions(test, results)
        self.assertEqual(stats["censored"], 1)
        self.assertEqual(stats["resolved"] + 1, stats["buy"])
        test[0]["features"]["roundTripCostBps"] = 151
        self.assertEqual(predictions(model, test[:1])[0]["reason"], "OUTSIDE_TRAINING_SUPPORT")
        test[0]["verified"] = False
        self.assertEqual(predictions(model, test[:1])[0]["action"], "BLOCK")

    def test_early_momentum_needs_resolved_profitable_prior_launches(self):
        rows = dataset([screen(i, 20_000 + 250*i) for i in range(96)])
        for r in rows:
            r["earlyPool"] = True
            r["features"].update(maxImpactBps=40, roundTripCostBps=50)
        train, cal, test = rows[:60], rows[60:80], rows[80:]
        def fitted():
            return fit(train, cal, cal[0]["start"], test[0]["start"])
        for r in cal:
            if r["net"] < 0:
                r["net"] = -1000
        model = fitted()
        self.assertTrue(model["earlyPoolValidated"])
        self.assertIn("EARLY_MOMENTUM", {p["reason"] for p in predictions(model, test)})
        del model["earlyPoolValidated"]
        self.assertEqual({p["reason"] for p in predictions(model, test)}, {"EARLY_POOL_SUPPORT"})
        cal[1]["net"] = None
        self.assertFalse(fitted().get("earlyPoolValidated"))
        for r in cal:
            r["net"] = -1000
        self.assertFalse(fitted().get("earlyPoolValidated"))

    def test_entry_reference_uses_one_executable_screen_per_mint(self):
        rows = [screen(i, 1000 + 250*i) for i in range(8)]
        rows[3]["entryGate"] = False
        rows[4]["shield"] = "BLOCK"
        rows[6]["earlyPool"] = True
        rows[7]["signal"] = ""
        scores = [100, 2, 3, 100, 100, 1, 100, 100]
        self.assertEqual(entry_reference(rows, scores), {"mints": 3, "medianScore": 2})
        rows[2]["verified"] = False
        self.assertIsNone(entry_reference(rows, scores))

    def test_cost_confirmed_reference_is_opt_in_and_requires_momentum(self):
        rows = dataset([screen(i, 20_000 + 250*i) for i in range(96)])
        for r in rows:
            r["features"].update(roundTripCostBps=80, momentum_h1=5)
        model = fit(rows[:60], rows[60:80], rows[60]["start"], rows[80]["start"])
        # Isolate the relative trial from the strict BUY head.
        model["coverage"] = {}
        trial = model["paperTrial"]
        self.assertEqual(trial["entryReference"]["mints"], 5)
        trial["medianScore"] = 1
        trial["entryReference"]["medianScore"] = -1
        r = copy.deepcopy(rows[80])
        r["features"]["momentum_m5"] = 2
        self.assertEqual(predictions(model, [r])[0]["action"], "WAIT")
        model["useEntryReferenceTrial"] = True
        self.assertEqual(predictions(model, [r])[0]["reason"], "PAPER_MOMENTUM_TRIAL")
        r["features"]["momentum_m5"] = 1
        self.assertEqual(predictions(model, [r])[0]["action"], "WAIT")
        r["features"]["momentum_m5"] = 2
        r["earlyPool"] = True
        self.assertEqual(predictions(model, [r])[0]["reason"], "EARLY_POOL_SUPPORT")

    def test_trial_selects_daily_context_on_mature_prior_probes(self):
        rows = dataset([screen(i, 20_000 + i*250) for i in range(96)])
        for i, r in enumerate(rows):
            r["features"] = dict(maxImpactBps=40, roundTripCostBps=80, momentum_h24=i%2,
                                 txnShare5mOf1h=.2, momentum_m5=i%3)
            r["net"] = 40_000 if i%2 else -20_000
        train, cal = rows[:60], rows[60:80]
        at = rows[80]["start"]
        cal[-1]["end"] = at
        trial = fit(train, cal, cal[0]["start"], at)["paperTrial"]
        validation = trial["momentumValidation"]
        self.assertEqual(validation["resolved"], 19)
        self.assertLess(validation["momentumMAE"], validation["baselineMAE"])
        self.assertIn("momentum_h24", trial["features"])
        cal[-1]["net"] = -999_999
        self.assertEqual(fit(train, cal, cal[0]["start"], at)["paperTrial"], trial)
        for r in cal:
            r["net"] = -20_000 if r["features"]["momentum_h24"] else 40_000
        fallback = fit(train, cal, cal[0]["start"], at).get("paperTrial", {})
        self.assertNotIn("momentum_h24", fallback.get("features", []))


class PaperInferenceTests(unittest.TestCase):
    def test_archived_model_uses_its_original_feature_order(self):
        row = screen(1, 1500)
        row["features"].update(momentum_h24=150, txnShare5mOf1h=.4)
        model = dict(features=["momentum_m5", "netVolumeFlow1h"],
                     heads={"alpha": {"state": "UNCALIBRATED", "model": "fixture"}, "risk": {"state": "INSUFFICIENT"}})
        with patch("models.raw_prob", return_value=[.5]) as predict:
            predictions(model, [row])
        self.assertEqual(predict.call_args.args[2].tolist(), [[1, -.2]])

    def test_watch_scores_new_screens_while_training(self):
        from run import watch
        connected = MagicMock()
        db = connected.__enter__.return_value
        db.execute.return_value.fetchone.side_effect = [(1, "prior"), (1, "prior"), (2, "prior"), (2, "new")]
        fitting, finish = Event(), Event()
        scored = []

        def train(_):
            fitting.set()
            finish.wait(timeout=5)

        def score(_):
            self.assertTrue(fitting.wait(timeout=2))
            scored.append(True)
            if len(scored) == 3:
                finish.set()
                raise InterruptedError

        with patch.dict(os.environ, DATABASE_URL="test"), patch("run.psycopg.connect", return_value=connected), \
                patch("run.train_once", side_effect=train) as fit_job, patch("run.infer", side_effect=score), \
                patch("run.time.sleep"), self.assertRaises(InterruptedError):
            watch(None)
        fit_job.assert_called_once()
        self.assertEqual(db.execute.call_count, 4)

    @unittest.skipUnless(os.getenv("DATABASE_URL") or os.getenv("MOONARCH_TEST_DATABASE_URL"), "requires PostgreSQL")
    def test_model_rollover_scores_both_artifacts_once(self):
        import psycopg
        from run import infer_rows
        with psycopg.connect(os.getenv("MOONARCH_TEST_DATABASE_URL") or os.environ["DATABASE_URL"]) as db:
            db.execute("""CREATE TEMP TABLE research_runs
                (id text,artifact jsonb,screen_through bigint,quote_through bigint,created_at timestamptz)""")
            db.execute("""CREATE TEMP TABLE research_predictions
                (run_id text,screen_id bigint,prediction jsonb,PRIMARY KEY(run_id,screen_id))""")
            db.execute("CREATE TEMP TABLE paper_screen_model(screen_id bigint,run_id text)")
            db.execute("CREATE TEMP TABLE paper_model_checkpoints(run_id text,artifact jsonb)")
            db.execute("CREATE TEMP TABLE paper_screen_checkpoint(screen_id bigint,run_id text)")
            db.execute("CREATE TEMP TABLE paper_checkpoint_predictions (LIKE research_predictions INCLUDING ALL)")
            db.execute("INSERT INTO paper_model_checkpoints VALUES ('pinned','{}')")
            db.execute("INSERT INTO paper_screen_checkpoint VALUES (102,'pinned')")
            db.execute("""INSERT INTO research_runs VALUES ('prior','{}',90,0,now()),('new','{}',101,0,now())""")
            db.execute("INSERT INTO paper_screen_model VALUES (101,'prior'),(102,'new')")
            rows = [dict(id=i, at=stamp(1000+i), shield="BLOCK", mint=str(i), symbol="TEST") for i in (101,102)]
            infer_rows(db,rows)
            infer_rows(db,rows)
            found = db.execute("""SELECT screen_id,run_id,prediction->>'action'
                                  FROM research_predictions ORDER BY screen_id,run_id""").fetchall()
            self.assertEqual(found, [(101,"new","BLOCK"), (101,"prior","BLOCK"), (102,"new","BLOCK")])
            self.assertEqual(db.execute("SELECT screen_id,run_id FROM paper_checkpoint_predictions").fetchall(),
                             [(102, "pinned")])
            self.assertTrue(db.execute("SELECT bool_and((prediction->>'recordedAt')::timestamptz IS NOT NULL) FROM research_predictions").fetchone()[0])


if __name__ == "__main__":
    unittest.main()
