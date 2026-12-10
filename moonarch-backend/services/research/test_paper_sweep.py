import unittest

from paper_sweep import trial_actions, score, select_candidate


def row(at, **changes):
    value=dict(start=at,at="2026-12-10T00:00:00+00:00",mint=str(at),pool=at,
               signal=str(at),verified=True,entryGate=True,shield="BLOCK",
               simulationEligible=True,features=dict(maxImpactBps=40,roundTripCostBps=70),
               net=-5000,end=at+180)
    return dict(value,**changes)


class PaperSweepTests(unittest.TestCase):
    def setUp(self):
        self.model=dict(paperTrial=dict(bounds=dict(maxImpactBps=[0,50],roundTripCostBps=[0,100]),peerWindow=64))
        self.pred=dict(action="WAIT",reason="RISK_OR_EDGE",risk=.1,
                       trialMedianNet=-.006,trialCutoff=-.005)

    def test_relaxation_never_overrides_security_or_unsupported_quotes(self):
        for change in (dict(verified=False),dict(entryGate=False),dict(simulationEligible=False),
                       dict(earlyPool=True),dict(features=dict(maxImpactBps=75,roundTripCostBps=70))):
            self.assertEqual(trial_actions(self.model,[row(0,**change)],[self.pred],.15,.003),[False])
        for reason in ("AR_SHIELD_BLOCK","ENTRY_GATE","PRICE_IMPACT_UNVERIFIED_OR_HIGH","CALIBRATION_INCOMPLETE"):
            self.assertEqual(trial_actions(self.model,[row(0)],[dict(self.pred,reason=reason)],.15,.003),[False])
        self.assertEqual(trial_actions(self.model,[row(0)],[self.pred],.15,.003),[True])

    def test_future_scores_and_outcomes_cannot_change_an_earlier_signal(self):
        rows=[row(i*300) for i in range(5)]
        pred=[dict(self.pred,risk=0) for _ in rows]
        before=trial_actions(self.model,rows,pred,.15,.003)
        rows[0]["net"]=999999
        pred[-1]["trialMedianNet"]=999999
        self.assertEqual(trial_actions(self.model,rows,pred,.15,.003)[0],before[0])

    def test_unobserved_exit_stops_replay_and_never_becomes_zero_profit(self):
        rows=[row(0,net=None,end=None),row(300,net=50000)]
        report=score(rows,[True,True],0,600)
        self.assertEqual(report["unresolved"],1)
        self.assertEqual(report["trades"],0)
        self.assertIsNone(report["endingNav"])
        self.assertEqual(report["censoredSignals"],1)

    def test_holdout_cannot_select_a_replacement_and_positive_net_must_beat_baseline(self):
        def variant(name,validation,holdout):
            return dict(name=name,validation=dict(tradesPerHour=2,realized=validation,unresolved=0),
                        holdout=dict(tradesPerHour=2,realized=holdout,unresolved=0))
        variants=[variant("pinned",.1,.1),variant("winner",.3,-.1),variant("runner_up",.2,10)]
        self.assertEqual(select_candidate(variants),("winner",False))
        variants[1]["holdout"]["realized"] = .05
        self.assertEqual(select_candidate(variants),("winner",False))
        variants[1]["holdout"]["realized"] = .2
        self.assertEqual(select_candidate(variants),("winner",True))


if __name__=="__main__":
    unittest.main()
