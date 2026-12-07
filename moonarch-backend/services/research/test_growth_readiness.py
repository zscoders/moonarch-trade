import unittest
from datetime import datetime, timedelta, timezone
from growth_readiness import USDC, GROWTH_TICKS, coverage, entry_budget, has_full_exit_path


class GrowthCoverageTests(unittest.TestCase):
    def test_slot_and_aggregate_budgets_use_settled_equity(self):
        self.assertEqual(entry_budget(30*USDC, 8*USDC, 0, 0), 5*USDC)
        self.assertEqual(entry_budget(40*USDC, 8*USDC, 0, 0), 6*USDC)
        self.assertEqual(entry_budget(55*USDC, 8*USDC, 0, 0), 7_500_000)
        self.assertEqual(entry_budget(100*USDC-1, 20*USDC, USDC, 1), 0)
        self.assertEqual(entry_budget(100*USDC, 20*USDC, 0, 0), 5*USDC)
        self.assertEqual(entry_budget(100*USDC, 20*USDC, 25*USDC, 5), 5*USDC)
        self.assertEqual(entry_budget(100*USDC, 20*USDC, 8*USDC, 6), 0)
        self.assertEqual(entry_budget(100*USDC, 20*USDC, 30*USDC, 1), 0)
        self.assertEqual(entry_budget(30*USDC, 200_000, 0, 0), 0)

    def test_archived_probe_requires_exact_size_and_separate_path_coverage(self):
        header = dict(schema="ar-replay/1", screenThrough=1, quoteThrough=12)
        rows = [dict(verified=True, shield="PASS", quantity="999", path=[])]
        wrong = coverage(header, rows, 30*USDC, 8*USDC, 0, 0)
        self.assertEqual(wrong["verifiedBuyProbes"], 1)
        self.assertEqual(wrong["exactSizeBuyProbes"], 0)
        # A one-USDC probe cannot label a five-USDC position.
        exact = coverage(header, rows, 100*USDC, 8*USDC, 25*USDC, 5)
        self.assertEqual(exact["exactSizePass"], 0)
        self.assertEqual(exact["exactSizePassWith90mPath"], 0)

    def test_90_minute_path_needs_each_exact_tick_in_its_own_window(self):
        start = datetime(2026, 1, 1, tzinfo=timezone.utc)
        path = [dict(tick=k, at=(start+timedelta(seconds=k*15)).isoformat(), issue="", proceeds="1")
                for k in range(1, GROWTH_TICKS+1)]
        row = dict(at=start.isoformat(), path=path)
        self.assertTrue(has_full_exit_path(row))
        path[-1]["at"] = path[-2]["at"]
        self.assertFalse(has_full_exit_path(row))


if __name__ == "__main__":
    unittest.main()
