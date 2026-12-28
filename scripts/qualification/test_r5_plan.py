import importlib.util
from pathlib import Path
import unittest
from collections import Counter

spec = importlib.util.spec_from_file_location("r5_plan", Path(__file__).with_name("r5_plan.py"))
r5 = importlib.util.module_from_spec(spec)
spec.loader.exec_module(r5)


class PlanTests(unittest.TestCase):
    def test_complete_75_run_ledger_and_alternation(self):
        plan = r5.run_plan(20261228)
        runs = plan["short_runs"]
        self.assertEqual(len(runs), 75)
        self.assertEqual(len({r["run_id"] for r in runs}), 75)
        counts = Counter((r["version"], r["mode"], r["sessions"]) for r in runs)
        self.assertEqual(len(counts), 15)
        self.assertEqual(set(counts.values()), {5})
        for run in runs:
            self.assertEqual(run["planned_requests"], 30_000_000)
            self.assertEqual(run["status"], "NOT_RUN")
            self.assertEqual(run["max_response_payload_bytes"], 1024 if run["mode"] == "T" else None)
            if run["mode"] == "T":
                self.assertEqual(run["version"], "candidate")
                self.assertEqual(run["candidate_response_reservation_bytes"], 1034)
        # Every adjacent P/M pair uses both versions; neither always runs first.
        first_versions = set()
        for index, run in enumerate(runs):
            if run["mode"] != "T" and (index == 0 or runs[index-1]["mode"] != run["mode"] or runs[index-1]["sessions"] != run["sessions"] or runs[index-1]["repetition"] != run["repetition"]):
                pair = runs[index:index+2]
                self.assertEqual({r["version"] for r in pair}, {"reference", "candidate"})
                first_versions.add(pair[0]["version"])
        self.assertEqual(first_versions, {"reference", "candidate"})

    def test_deterministic_order_and_distinct_seed(self):
        self.assertEqual(r5.run_plan(1), r5.run_plan(1))
        self.assertNotEqual(r5.run_plan(1)["short_runs"], r5.run_plan(2)["short_runs"])

    def test_durability_and_supplementary_are_separate(self):
        plan = r5.run_plan(1)
        long = plan["durability"]
        self.assertEqual((long["sessions"], long["measure_seconds"], long["planned_requests"], long["windows"]), (100, 7200, 720_000_000, 24))
        self.assertEqual((long["idle_before_warmup_seconds"], long["idle_after_drain_seconds"]), (600, 600))
        self.assertEqual(len(plan["supplementary"]), 2)
        self.assertFalse(plan["ready_to_run"])

    def test_virtual_link_and_missing_clock_cannot_qualify(self):
        facts = {"physical_cores_observed": 6, "memtotal_bytes_observed": 31 << 30,
                 "physical_interfaces": [{"operstate": "up", "speed_mbps": 1000, "mtu": "1500"}],
                 "virtual_interfaces": [{"speed_mbps": 10000}], "clock_residual_error_bound_ns": None}
        verdict = r5.admission(facts)
        self.assertFalse(verdict["qualified_for_D078"])
        self.assertIn("NO_ACTIVE_PHYSICAL_10GB_MTU1500_WITNESS", verdict["blockers"])
        self.assertIn("CLOCK_ERROR_BOUND_NOT_QUALIFIED", verdict["blockers"])

    def test_declarations_alone_never_admit_lab(self):
        facts = {"peer_host": "declared-b", "physical_cores_observed": 8,
                 "memtotal_bytes_observed": 32 << 30,
                 "physical_interfaces": [{"operstate": "up", "speed_mbps": 10000, "mtu": "1500"}],
                 "dedicated_cpu_allocation_verified": True, "dedicated_path_verified": True,
                 "clock_verified": True, "clock_residual_error_bound_ns": 50000}
        self.assertFalse(r5.admission(facts)["qualified_for_D078"])
        facts["clock_residual_error_bound_ns"] = 50001
        self.assertIn("CLOCK_ERROR_BOUND_NOT_QUALIFIED", r5.admission(facts)["blockers"])


if __name__ == "__main__":
    unittest.main()
