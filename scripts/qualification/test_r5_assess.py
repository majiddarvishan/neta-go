import importlib.util
from pathlib import Path
import unittest


def module(name):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(name + ".py"))
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


assess = module("r5_assess")
plan = module("r5_plan")


def synthetic_metrics(p99=1940000):
    counts = {key: 0 for key in set(assess.COUNTS + assess.FAILURE_COUNTS)}
    counts.update(planned=30000000, offered=30000000, accepted=30000000, unique_success=30000000)
    return {"counts": counts, "duration_seconds": 300, "rate_per_second": 100000,
            "environment_admitted": True, "raw_evidence_verified": True, "recorder_drops": 0,
            "generator_120k_qualified": True, "open_loop": True,
            "offered_each_second": [100000] * 299 + [99999], "offered_after_measurement": 1,
            "latency_unique_samples": 30000000, "injection_lag_p99_ns": 100000,
            "last_offer_slip_ns": 1000000,
            "clock": {"verified": True, "before_and_after": True,
                      "residual_error_bound_ns": 50000, "max_sample_gap_ns": 1000000000},
            "one_way_p99_ns": p99}


class AssessmentTests(unittest.TestCase):
    def test_published_error_interval_examples_and_exact_boundaries(self):
        for p99, expected in ((1940000, "ACCEPT_SUPPLIED_METRICS"), (1980000, "INCONCLUSIVE"),
                              (2060000, "REJECT_LATENCY"), (1950000, "ACCEPT_SUPPLIED_METRICS"),
                              (2050000, "INCONCLUSIVE"), (2050001, "REJECT_LATENCY")):
            with self.subTest(p99=p99):
                self.assertEqual(assess.assess_run(synthetic_metrics(p99))["verdict"], expected)

    def test_health_failure_precedes_unknown_clock_or_missing_evidence(self):
        for key in assess.FAILURE_COUNTS:
            with self.subTest(key=key):
                result = assess.assess_run({"counts": {key: 1}})
                self.assertEqual(result["verdict"], "REJECT_HEALTH")
                self.assertIn(key, result["reasons"])

    def test_missing_data_never_invents_zero_or_definite_loss(self):
        self.assertEqual(assess.assess_run({})["verdict"], "INCONCLUSIVE")
        metrics = synthetic_metrics()
        metrics["counts"]["unique_success"] -= 1
        metrics["counts"]["without_result"] = 1
        result = assess.assess_run(metrics)
        self.assertEqual(result["verdict"], "INCONCLUSIVE")
        self.assertIn("MISSING_RESULT_OR_OFFER_NOT_PROVED_LOSS", result["reasons"])

    def test_all_instrument_and_environment_gates_are_needed(self):
        edits = (("environment_admitted", False), ("raw_evidence_verified", False),
                 ("recorder_drops", 1), ("recorder_drops", False), ("generator_120k_qualified", False),
                 ("open_loop", False), ("offered_each_second", [100000] * 299),
                 ("injection_lag_p99_ns", 100001), ("last_offer_slip_ns", 1000001))
        for key, value in edits:
            with self.subTest(key=key):
                metrics = synthetic_metrics()
                metrics[key] = value
                self.assertEqual(assess.assess_run(metrics)["verdict"], "INCONCLUSIVE")
        for key, value in (("residual_error_bound_ns", 50001), ("max_sample_gap_ns", 1000000001),
                           ("before_and_after", False), ("verified", False)):
            metrics = synthetic_metrics()
            metrics["clock"][key] = value
            self.assertEqual(assess.assess_run(metrics)["verdict"], "INCONCLUSIVE")
        metrics = synthetic_metrics()
        metrics["offered_each_second"][17] = 98999
        self.assertEqual(assess.assess_run(metrics)["verdict"], "INCONCLUSIVE")

    def test_samples_and_per_second_counts_are_reconciled(self):
        for field in ("latency_unique_samples", "offered_after_measurement"):
            metrics = synthetic_metrics()
            metrics.pop(field)
            self.assertEqual(assess.assess_run(metrics)["verdict"], "INCONCLUSIVE")
        metrics = synthetic_metrics()
        metrics["latency_unique_samples"] -= 1
        self.assertIn("LATENCY_SAMPLE_COVERAGE_NOT_RECONCILED", assess.assess_run(metrics)["reasons"])
        metrics = synthetic_metrics()
        metrics["offered_each_second"][-1] -= 1
        self.assertIn("PER_SECOND_OFFERS_NOT_RECONCILED", assess.assess_run(metrics)["reasons"])

    def test_all_three_conservation_equalities_and_invalid_counts(self):
        for field in ("planned", "accepted", "unique_success"):
            metrics = synthetic_metrics()
            metrics["counts"][field] -= 1
            self.assertEqual(assess.assess_run(metrics)["verdict"], "INCONCLUSIVE")
        for value in (-1, True, 1.5):
            metrics = synthetic_metrics()
            metrics["counts"]["accepted"] = value
            with self.assertRaises(ValueError):
                assess.assess_run(metrics)

    def test_nearest_rank_is_global_and_integer_exact(self):
        self.assertEqual(assess.nearest_rank(list(range(1, 101)), 99, 100), 99)
        self.assertEqual(assess.nearest_rank([1000000] + [10] * 99, 99, 100), 10)
        self.assertEqual(assess.nearest_rank([1000000] + [10] * 99, 999, 1000), 1000000)
        for samples in ([], [-1], [float("nan")], [True]):
            with self.assertRaises(ValueError):
                assess.nearest_rank(samples, 99, 100)

    def test_75_votes_need_all_five_and_never_erase_rejection(self):
        ledger = plan.run_plan(20261228)
        outcomes = {r["run_id"]: {"verdict": "ACCEPT_SUPPLIED_METRICS"} for r in ledger["short_runs"]}
        self.assertEqual({v["verdict"] for v in assess.assess_suite(ledger, outcomes)["cases"].values()}, {"ACCEPT_SUPPLIED_METRICS"})
        first = ledger["short_runs"][0]
        key = f'{first["version"]}/{first["mode"]}/s{first["sessions"]}'
        outcomes.pop(first["run_id"])
        self.assertEqual(assess.assess_suite(ledger, outcomes)["cases"][key]["verdict"], "INCONCLUSIVE")
        same_case = next(r for r in ledger["short_runs"] if r["run_id"] in outcomes and (r["version"], r["mode"], r["sessions"]) == (first["version"], first["mode"], first["sessions"]))
        outcomes[same_case["run_id"]] = {"verdict": "REJECT_HEALTH"}
        self.assertEqual(assess.assess_suite(ledger, outcomes)["cases"][key]["verdict"], "REJECT")
        self.assertEqual(assess.assess_suite(ledger, {})["durability"], "NOT_ASSESSED_BY_SHORT_SUITE")


if __name__ == "__main__":
    unittest.main()
