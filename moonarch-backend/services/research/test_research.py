import copy
import os
import unittest
from experiment import evaluate, entry_coverage, model_decisions
from models import available, fit, predictions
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


class PaperInferenceTests(unittest.TestCase):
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
            db.execute("""INSERT INTO research_runs VALUES ('prior','{}',90,0,now()),('new','{}',101,0,now())""")
            db.execute("INSERT INTO paper_screen_model VALUES (101,'prior'),(102,'new')")
            rows = [dict(id=i, at=stamp(1000+i), shield="BLOCK", mint=str(i), symbol="TEST") for i in (101,102)]
            infer_rows(db,rows)
            infer_rows(db,rows)
            found = db.execute("""SELECT screen_id,run_id,prediction->>'action'
                                  FROM research_predictions ORDER BY screen_id,run_id""").fetchall()
            self.assertEqual(found, [(101,"new","BLOCK"), (101,"prior","BLOCK"), (102,"new","BLOCK")])


if __name__ == "__main__":
    unittest.main()
