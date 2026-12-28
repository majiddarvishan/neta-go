"""Synthetic, small-data tests only; no R5 load or physical admission claims."""
import copy
import hashlib
import importlib.util
import json
from pathlib import Path
import random
import struct
import subprocess
import sys
import tempfile
import unittest

SPEC = importlib.util.spec_from_file_location("r5_reconcile_under_test", Path(__file__).with_name("r5_reconcile.py"))
r5 = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(r5)

NS = 1_000_000_000
OFFSET = 400_000
WALL = 1_700_000_000_000_000_000
FIELDS = dict(zip(("id", "session", "phase", "direction", "kind", "result", "connection", "sequence", "bytes", "mono", "wall", "plan", "aux"), range(13)))


class Fixture:
    def __init__(self, directory, **overrides):
        self.root = Path(directory)
        self.a, self.b = self.root / "a", self.root / "b"
        self.a.mkdir()
        self.b.mkdir()
        self.config = {"sessions": 2, "rate_per_second": 4, "duration_ns": NS,
                       "warmup_ns": 0, "drain_ns": 35 * NS, "mode": "T", "workload": "async", "direction": 0}
        self.config.update(overrides)
        self.events = {0: [], 1: []}

    def plan(self, ident, phase=2, direction=0):
        start = (10 if phase == 1 else 100) * NS
        if direction == 1:
            start += 400 * NS
        factor = 2 if self.config["workload"] == "bidirectional" or self.config["direction"] in ("both", "bidirectional") else 1
        return start + ident * NS * factor // self.config["rate_per_second"]

    def event(self, ident, kind, *, phase=2, direction=0, result=0, lag=20, latency=1000, rtt=3000, aux=0, **changes):
        host = direction if kind in (1, 2, 5, 7) else 1 - direction
        plan = self.plan(ident, phase, direction)
        source_mono = plan + lag
        event_mono = source_mono + {1: 0, 2: 5, 3: latency, 4: latency + 100, 5: rtt, 6: 0, 7: 0}[kind]
        if host != direction:
            event_mono += 400 * NS if host == 1 else -400 * NS
        # All hosts have the same wall epoch; B's wall is OFFSET ahead.
        event_wall = WALL + event_mono - (400 * NS if host == 1 else 0) + (OFFSET if host == 1 else 0)
        values = {"id": ident, "session": ident % self.config["sessions"], "phase": phase, "direction": direction,
                  "kind": kind, "result": result, "connection": (100 if host == 0 else 900) + ident % self.config["sessions"],
                  "sequence": ident + 1, "bytes": 1024, "mono": event_mono, "wall": event_wall, "plan": plan, "aux": aux}
        values.update(changes)
        row = tuple(values[name] for name in FIELDS)
        self.events[host].append(row)
        return row

    def success(self, ident, **kwargs):
        for kind in (1, 2, 3, 4, 5):
            self.event(ident, kind, **kwargs)

    def rejected(self, ident, result=1, **kwargs):
        self.event(ident, 1, **kwargs)
        self.event(ident, 2, result=result, **kwargs)

    def manifest(self, host):
        directory = self.a if host == 0 else self.b
        files = {}
        for name in ("events.bin", "resources.csv"):
            data = (directory / name).read_bytes()
            files[name] = {"sha256": hashlib.sha256(data).hexdigest(), "bytes": len(data)}
        config = copy.deepcopy(self.config)
        if config["workload"] == "bidirectional":
            config["direction"] = host
        count = len(self.events[host])
        return {"schema": 1, "run_id": "synthetic-unit-fixture", "role": "client" if host == 0 else "server",
                "implementation": "candidate-unit-fixture", "config": config,
                "recorder": {"attempted": count, "recorded": count, "dropped": 0, "write_errors": 0, "queue_high_water": 3},
                "files": files, "generator": []}

    def write(self, shuffle=False):
        for host, directory in ((0, self.a), (1, self.b)):
            events = list(self.events[host])
            if shuffle:
                random.Random(901 + host).shuffle(events)
            with (directory / "events.bin").open("wb") as stream:
                stream.write(r5.HEADER.pack(b"NETAR5EV", 1, 64))
                for event in events:
                    stream.write(r5.EVENT.pack(*event))
            (directory / "resources.csv").write_text("time_ns,rss_bytes\n0,1024\n", encoding="utf-8")
            self.set_manifest(host, self.manifest(host))
        return self

    def get_manifest(self, host):
        return json.loads(((self.a if host == 0 else self.b) / "manifest.json").read_text(encoding="utf-8"))

    def set_manifest(self, host, value):
        ((self.a if host == 0 else self.b) / "manifest.json").write_text(json.dumps(value), encoding="utf-8")

    def mutate(self, host, predicate, **changes):
        for i, row in enumerate(self.events[host]):
            if predicate(row):
                row = list(row)
                for name, value in changes.items():
                    row[FIELDS[name]] = value
                self.events[host][i] = tuple(row)

    def clock(self, **changes):
        path = self.root / "clock.csv"
        lines = ["time_a_ns,offset_b_minus_a_ns,residual_error_bound_ns,verified,jump"]
        # Includes both the warmup and measurement ranges with <=1 second gaps.
        for second in range(9, 103 + (self.config["duration_ns"] + NS - 1) // NS):
            row = {"time": WALL + second * NS, "offset": OFFSET, "error": 1000, "verified": "true", "jump": "false"}
            row.update(changes)
            lines.append(f'{row["time"]},{row["offset"]},{row["error"]},{row["verified"]},{row["jump"]}')
        path.write_text("\n".join(lines) + "\n", encoding="utf-8")
        return path

    def same_host(self):
        # Replace the fixture's process-local epochs with one common monotonic
        # epoch, not UTC and not a fabricated external synchronization witness.
        for host in (0, 1):
            for i, event in enumerate(self.events[host]):
                row = list(event)
                row[FIELDS["mono"]] = row[FIELDS["wall"]] = event[FIELDS["wall"]] - WALL - (OFFSET if host else 0)
                row[FIELDS["plan"]] -= 400 * NS if event[FIELDS["direction"]] == 1 else 0
                self.events[host][i] = tuple(row)
        self.write(shuffle=True)
        for host in (0, 1):
            manifest = self.get_manifest(host)
            manifest.update(scope="single-host", clock={
                "domain": "linux-clock-monotonic", "boot_id": "01234567-89ab-cdef-0123-456789abcdef",
                "time_namespace": "time:[4026531834]", "shared_host_clock": True,
                "timestamp_field": "WallNS", "utc_is_manifest_only": True})
            self.set_manifest(host, manifest)
        return self

    def run(self, **kwargs):
        return r5.reconcile(self.a, self.b, chunk_records=3, fan_in=2, **kwargs)


def stream(result, phase=2, direction=0):
    return next(s for s in result["streams"] if s["phase_code"] == phase and s["direction_code"] == direction)


def issue_codes(result):
    return {entry["code"] for entry in result["issues"]}


class ReconcileTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="neta-r5-test-")
        self.addCleanup(self.temporary.cleanup)
        self.path = Path(self.temporary.name)

    def fixture(self, **kwargs):
        return Fixture(self.path, **kwargs)

    def test_out_of_order_and_callback_before_api_return(self):
        f = self.fixture()
        for ident in range(4):
            f.success(ident)
        # API can return after its callback. It is not an admission timestamp.
        f.mutate(0, lambda e: e[4] == 2, mono=101 * NS)
        f.write(shuffle=True)
        result = f.run()
        measure = stream(result)
        self.assertEqual(measure["counts"]["unique_success"], 4)
        self.assertEqual(measure["counts"]["accepted"], 4)
        self.assertEqual(measure["counts"]["without_result"], 0)
        self.assertEqual(measure["latency_ns"]["rtt"]["p99_ns"], 3000)
        self.assertEqual(result["verdict"], "INCONCLUSIVE")
        self.assertTrue(result["raw_acquisition"]["verified"])
        self.assertFalse(measure["latency_ns"]["one_way"]["available"])
        self.assertIsNone(measure["latency_ns"]["one_way"]["p99_ns"])
        self.assertIsNone(measure["metrics"]["one_way_p99_ns"])
        self.assertEqual(result["actual_R5_execution"], "NOT_ESTABLISHED")
        self.assertEqual(result["performance_gate"], "DISABLED")
        self.assertFalse(measure["metrics"]["environment_admitted"])

    def test_rejection_precedes_absent_clock_and_lab(self):
        f = self.fixture()
        f.rejected(0, result=2)  # direct Busy is not an accepted Busy completion
        f.write()
        result = f.run()
        c = stream(result)["counts"]
        self.assertEqual(result["verdict"], "REJECT_HEALTH")
        self.assertEqual(c["direct_rejects"], 1)
        self.assertEqual(c["accepted"], 0)
        self.assertEqual(c["busy"], 0)
        self.assertEqual(c["unoffered"], 3)

    def test_final_errors_are_disjoint_and_timeout_not_rewritten_by_late_ok(self):
        f = self.fixture(rate_per_second=6)
        for ident, result in enumerate((2, 3, 4, 5, 6)):
            f.event(ident, 1)
            f.event(ident, 2)
            f.event(ident, 5, result=result, bytes=0)
        # A later OK callback after timeout is extra, not a successful retry.
        f.event(1, 5, rtt=4000)
        f.rejected(5)
        f.write(shuffle=True)
        result = f.run()
        c = stream(result)["counts"]
        self.assertEqual([c[k] for k in ("accepted", "direct_rejects", "unique_success", "busy", "timeouts", "status_errors", "other_final_errors")],
                         [5, 1, 0, 1, 1, 1, 2])
        self.assertEqual(c["duplicate_responses"], 1)
        self.assertEqual(c["wrong_responses"], 1)
        self.assertEqual(result["verdict"], "REJECT_HEALTH")

    def test_duplicate_handler_and_reply_do_not_make_success(self):
        f = self.fixture(rate_per_second=1, sessions=1)
        f.success(0)
        f.event(0, 3)
        f.event(0, 4)
        f.write()
        result = f.run()
        c = stream(result)["counts"]
        self.assertEqual(c["unique_success"], 0)
        self.assertEqual(c["duplicate_requests"], 1)
        self.assertEqual(c["duplicate_events"], 1)
        self.assertEqual(result["verdict"], "REJECT_HEALTH")

    def test_duplicate_completion_even_identical_does_not_make_success(self):
        f = self.fixture(rate_per_second=1, sessions=1)
        f.success(0)
        f.event(0, 5, aux=1)
        f.write()
        c = stream(f.run())["counts"]
        self.assertEqual(c["unique_success"], 0)
        self.assertEqual(c["duplicate_responses"], 1)
        self.assertEqual(c["without_result"], 1)

    def test_payload_session_plan_and_local_mapping_mismatch(self):
        for field, value in (("bytes", 1023), ("session", 1), ("connection", 777), ("sequence", 777), ("plan", 999)):
            with self.subTest(field=field), tempfile.TemporaryDirectory(prefix="neta-r5-field-") as temporary:
                f = Fixture(temporary, rate_per_second=1)
                f.success(0)
                f.mutate(0, lambda e: e[4] == 5, **{field: value})
                f.write()
                result = f.run()
                self.assertEqual(stream(result)["counts"]["unique_success"], 0)
                self.assertEqual(stream(result)["counts"]["wrong_responses"], 1)
                self.assertEqual(result["verdict"], "REJECT_HEALTH")

    def test_host_local_connections_need_not_equal_and_zero_sequence_is_unknown(self):
        f = self.fixture(rate_per_second=1, sessions=1)
        f.success(0)
        f.mutate(0, lambda e: e[4] in (1, 2), connection=0, sequence=0)
        f.mutate(1, lambda e: True, connection=9999, sequence=0)
        f.write()
        c = stream(f.run())["counts"]
        self.assertEqual(c["unique_success"], 1)
        self.assertEqual(c["local_mapping_mismatches"], 0)

    def test_missing_completion_or_handler_is_not_definite_network_loss(self):
        f = self.fixture()
        f.success(0)
        f.events[0] = [e for e in f.events[0] if e[4] != 5]
        f.success(1)
        f.events[1] = [e for e in f.events[1] if not (e[0] == 1 and e[4] == 3)]
        f.write()
        result = f.run()
        c = stream(result)["counts"]
        self.assertEqual(result["verdict"], "INCONCLUSIVE")
        self.assertEqual(c["accepted"], 2)
        self.assertEqual(c["without_result"], 2)
        self.assertEqual(c["reply_without_completion"], 1)
        self.assertEqual(c["definite_request_losses"], 0)
        self.assertEqual(c["definite_response_losses"], 0)
        self.assertFalse(result["definite_network_loss_inferred_from_absence"])
        self.assertIn("MISSING_EVENTS_OR_UNOFFERED_NOT_PROVED_LOSS", issue_codes(result))

    def test_phases_and_directions_independent_same_ids(self):
        f = self.fixture(rate_per_second=4, warmup_ns=NS, workload="bidirectional")
        for phase in (1, 2):
            for direction in (0, 1):
                for ident in range(2):
                    f.success(ident, phase=phase, direction=direction, latency=1000 + direction * 300)
        f.write(shuffle=True)
        result = f.run(clock=f.clock())
        self.assertEqual(len(result["streams"]), 4)
        for phase in (1, 2):
            for direction in (0, 1):
                s = stream(result, phase, direction)
                self.assertEqual(s["counts"]["planned"], 2)
                self.assertEqual(s["counts"]["unique_success"], 2)
                self.assertEqual(s["latency_ns"]["one_way"]["p99_ns"], 1000 + direction * 300)
                self.assertEqual(s["metrics"]["rate_per_second"], 2)
        self.assertEqual(result["verdict"], "INCONCLUSIVE")

    def test_warmup_failure_not_merged_into_measurement_health(self):
        f = self.fixture(rate_per_second=1, warmup_ns=NS)
        f.rejected(0, phase=1)
        f.success(0, phase=2)
        f.write()
        result = f.run()
        self.assertEqual(result["verdict"], "INCONCLUSIVE")
        self.assertEqual(stream(result, 1)["assessment"]["verdict"], "REJECT_HEALTH")
        self.assertEqual(stream(result)["counts"]["direct_rejects"], 0)

    def test_optional_unoffered_and_unexpected_vs_intentional_disconnect(self):
        f = self.fixture(rate_per_second=3)
        f.event(0, 7)
        f.success(1)
        f.success(2)
        f.event(0, 6, aux=1)
        # Receiver disconnect between two proven Handler/Reply intervals.
        f.event(1, 6, aux=0, mono=500 * NS + NS // 2)
        f.write()
        result = f.run()
        c = stream(result)["counts"]
        self.assertEqual(c["explicit_unoffered"], 1)
        self.assertEqual(c["unoffered"], 1)
        self.assertEqual(c["unexpected_disconnects"], 1)
        self.assertEqual(c["intentional_disconnects"], 1)
        self.assertEqual(result["verdict"], "REJECT_HEALTH")

    def test_receiver_close_after_last_reply_is_ambiguous_not_fabricated_failure(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.event(0, 6, aux=0, mono=501 * NS)
        f.write()
        result = f.run()
        c = stream(result)["counts"]
        self.assertEqual(c["unexpected_disconnects"], 0)
        self.assertEqual(c["ambiguous_disconnects"], 1)
        self.assertEqual(result["verdict"], "INCONCLUSIVE")

    def test_internal_error_diagnostic_is_not_mistaken_for_disconnect(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.event(0, 6, aux=-1)
        f.write()
        result = f.run()
        c = stream(result)["counts"]
        self.assertEqual(c["unexpected_disconnects"], 0)
        self.assertEqual(c["internal_errors"], 1)
        self.assertEqual(result["verdict"], "REJECT_HEALTH")

    def test_sync_provisional_return_is_ambiguous_but_final_timeout_is_known(self):
        f = self.fixture(rate_per_second=1, sessions=1, workload="mixed")
        f.event(0, 1)
        f.event(0, 2, aux=1)
        f.event(0, 5, result=3, bytes=0)
        f.write()
        result = f.run()
        s = stream(result)
        self.assertEqual(s["counts"]["accepted"], 1)
        self.assertEqual(s["counts"]["timeouts"], 1)
        self.assertEqual(s["counts"]["sync_admission_ambiguous"], 1)
        self.assertIn("SYNC_ADMISSION_NOT_INDEPENDENT", s["anomalies"])
        self.assertEqual(result["verdict"], "REJECT_HEALTH")

    def test_sync_success_still_cannot_admit_generator_or_environment(self):
        f = self.fixture(rate_per_second=1, sessions=1, workload="mixed")
        f.success(0)
        f.mutate(0, lambda e: e[4] == 2, aux=1)
        f.write()
        manifest = f.get_manifest(0)
        manifest.update(environment_admitted=True, generator_120k_qualified=True, open_loop=True)
        f.set_manifest(0, manifest)
        result = f.run(clock=f.clock())
        s = stream(result)
        self.assertEqual(result["verdict"], "INCONCLUSIVE")
        self.assertFalse(s["metrics"]["environment_admitted"])
        self.assertFalse(s["metrics"]["generator_120k_qualified"])
        self.assertIn("SYNC_ADMISSION_NOT_INDEPENDENT", s["assessment"]["reasons"])

    def test_id_outside_plan_is_wrong_not_extra_success(self):
        f = self.fixture(rate_per_second=1)
        f.success(1)
        f.write()
        result = f.run()
        self.assertEqual(stream(result)["counts"]["unique_success"], 0)
        self.assertEqual(stream(result)["counts"]["wrong_responses"], 1)
        self.assertEqual(result["verdict"], "REJECT_HEALTH")

    def test_negative_rtt_is_unavailable_not_zero(self):
        f = self.fixture(rate_per_second=1)
        f.success(0, rtt=-1)
        f.write()
        result = f.run()
        self.assertEqual(result["verdict"], "INCONCLUSIVE")
        self.assertFalse(stream(result)["latency_ns"]["rtt"]["available"])
        self.assertIsNone(stream(result)["latency_ns"]["rtt"]["p99_ns"])
        self.assertIn("INVALID_LATENCY_SAMPLE", issue_codes(result))

    def test_exact_ranks_multiple_chunks_and_bounded_merge_fanin(self):
        f = self.fixture(rate_per_second=107, sessions=3)
        values = list(range(1, 108))
        random.Random(231).shuffle(values)
        for ident, value in enumerate(values):
            f.success(ident, lag=value, rtt=3 * value, latency=2 * value)
        f.write(shuffle=True)
        result = r5.reconcile(f.a, f.b, clock=f.clock(), chunk_records=2, fan_in=3)
        s = stream(result)
        self.assertEqual(s["latency_ns"]["injection_lag"],
                         {"available": True, "count": 107, "p50_ns": 54, "p99_ns": 106, "p999_ns": 107, "max_ns": 107})
        self.assertEqual(s["latency_ns"]["one_way"]["p99_ns"], 212)
        self.assertEqual(s["latency_ns"]["schedule_latency"]["p99_ns"], 318)
        for session in range(3):
            ordered = sorted(values[session::3])
            dist = s["per_session"][session]["latency_ns"]["injection_lag"]
            self.assertEqual(dist["count"], len(ordered))
            self.assertEqual(dist["p99_ns"], ordered[(len(ordered) * 99 + 99) // 100 - 1])
        for sort in (result["external_sort"]["events"], result["external_sort"]["samples"]):
            self.assertLessEqual(sort["max_buffer_records"], 2)
            self.assertLessEqual(sort["max_merge_inputs"], 3)
            self.assertGreater(sort["merge_passes"], 2)
        self.assertEqual(s["counts"]["unique_success"], 107)

    def test_five_minute_windows_keep_drain_completion_original_schedule(self):
        f = self.fixture(rate_per_second=1, duration_ns=601 * NS, sessions=2)
        for ident in range(601):
            f.success(ident, rtt=3 * NS if ident == 299 else 3000, latency=1000 + ident)
        f.write(shuffle=True)
        result = f.run(clock=f.clock())
        s = stream(result)
        self.assertEqual([w["counts"]["planned"] for w in s["windows"]], [300, 300, 1])
        self.assertEqual([w["counts"]["unique_success"] for w in s["windows"]], [300, 300, 1])
        self.assertEqual(s["windows"][0]["latency_ns"]["rtt"]["max_ns"], 3 * NS)
        self.assertEqual(s["windows"][1]["latency_ns"]["rtt"]["max_ns"], 3000)
        self.assertEqual(s["windows"][2]["latency_ns"]["one_way"]["max_ns"], 1600)
        self.assertEqual(s["per_second"][299]["unique_success"], 0)
        self.assertEqual(s["per_second"][302]["unique_success"], 2)

    def test_late_offer_and_drain_not_added_to_load_duration(self):
        f = self.fixture(rate_per_second=1)
        f.success(0, lag=NS + 200, rtt=35 * NS)
        f.write()
        s = stream(f.run())
        self.assertEqual(s["counts"]["unique_success"], 1)
        self.assertEqual(s["offered_after_phase"], 1)
        self.assertEqual(s["last_offer_slip_ns"], 200)
        self.assertEqual(s["drain_ns"], 35 * NS)
        self.assertEqual(s["metrics"]["duration_seconds"], 1)
        self.assertEqual(s["unique_success_after_phase"], 1)
        self.assertEqual(s["rates_per_second"]["unique_success_during_phase"], 0)

    def test_truncation_with_updated_hash_still_invalid(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.write()
        raw_path = f.a / "events.bin"
        raw_path.write_bytes(raw_path.read_bytes()[:-1])
        manifest = f.get_manifest(0)
        manifest["files"] = f.manifest(0)["files"]
        f.set_manifest(0, manifest)
        result = f.run()
        self.assertIn("TRUNCATED_EVENT", issue_codes(result))
        self.assertFalse(result["raw_acquisition"]["verified"])
        self.assertEqual(result["verdict"], "INCONCLUSIVE")

    def test_hash_length_header_version_and_record_size_validation(self):
        mutations = (b"wrong!!!" + struct.pack("<II", 1, 64),
                     r5.HEADER.pack(b"NETAR5EV", 2, 64), r5.HEADER.pack(b"NETAR5EV", 1, 63), b"tiny")
        for header in mutations:
            with self.subTest(header=header), tempfile.TemporaryDirectory(prefix="neta-r5-header-") as temporary:
                f = Fixture(temporary, rate_per_second=1)
                f.success(0)
                f.write()
                (f.a / "events.bin").write_bytes(header)
                result = f.run()
                self.assertIn("INVALID_EVENT_HEADER", issue_codes(result))
                self.assertIn("FILE_DIGEST_OR_LENGTH_MISMATCH", issue_codes(result))
                self.assertEqual(result["verdict"], "INCONCLUSIVE")

    def test_resource_digest_checked_not_physically_admitted(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.write()
        (f.b / "resources.csv").write_text("changed\n", encoding="utf-8")
        result = f.run()
        self.assertIn("FILE_DIGEST_OR_LENGTH_MISMATCH", issue_codes(result))
        self.assertFalse(result["raw_acquisition"]["verified"])

    def test_recorder_count_drop_write_and_lifecycle_errors_inconclusive(self):
        for key in ("recorded", "attempted", "dropped", "write_errors", "lifecycle", "error"):
            with self.subTest(key=key), tempfile.TemporaryDirectory(prefix="neta-r5-count-") as temporary:
                f = Fixture(temporary, rate_per_second=1)
                f.rejected(0)
                f.write()
                m = f.get_manifest(0)
                if key == "lifecycle":
                    m[key] = {"stop": {"error": "timeout"}, "wait_callbacks": {"error": "timeout"}}
                elif key == "error":
                    m[key] = "run incomplete"
                else:
                    m["recorder"][key] += 1
                f.set_manifest(0, m)
                result = f.run()
                self.assertFalse(result["raw_acquisition"]["verified"])
                self.assertEqual(result["verdict"], "INCONCLUSIVE")

    def test_run_config_implementation_and_role_mismatch(self):
        for key, value in (("run_id", "another-run"), ("implementation", "reference"), ("role", "dryrun"),
                           ("config", {"sessions": 100})):
            with self.subTest(key=key), tempfile.TemporaryDirectory(prefix="neta-r5-bind-") as temporary:
                f = Fixture(temporary)
                f.write()
                m = f.get_manifest(1)
                if key == "config":
                    m[key].update(value)
                else:
                    m[key] = value
                f.set_manifest(1, m)
                result = f.run()
                self.assertEqual(result["verdict"], "INCONCLUSIVE")
                self.assertEqual(result["streams"], [])
                self.assertIn("INVALID_OR_UNREADABLE_EVIDENCE", issue_codes(result))

    def test_boolean_schema_and_duplicate_json_keys_invalid(self):
        f = self.fixture()
        f.write()
        m = f.get_manifest(0)
        m["schema"] = True
        f.set_manifest(0, m)
        self.assertIn("INVALID_OR_UNREADABLE_EVIDENCE", issue_codes(f.run()))
        (f.a / "manifest.json").write_text('{"schema":1,"schema":1}', encoding="utf-8")
        self.assertIn("INVALID_OR_UNREADABLE_EVIDENCE", issue_codes(f.run()))

    def test_immutable_config_comparison_is_type_strict(self):
        f = self.fixture()
        f.write()
        m = f.get_manifest(1)
        m["config"]["warmup_ns"] = False
        f.set_manifest(1, m)
        result = f.run()
        self.assertIn("INVALID_OR_UNREADABLE_EVIDENCE", issue_codes(result))
        self.assertEqual(result["streams"], [])

    def test_wrong_host_orphan_and_invalid_tag_are_not_silently_accepted(self):
        f = self.fixture(rate_per_second=1)
        row = f.event(0, 5)
        f.events[0].clear()
        f.events[1].append(row)
        f.write()
        result = f.run()
        self.assertEqual(stream(result)["counts"]["wrong_responses"], 1)
        self.assertIn("EVENT_ON_WRONG_HOST", issue_codes(result))
        f.events[1].clear()
        f.event(0, 1, phase=3)
        f.write()
        result = f.run()
        self.assertIn("INVALID_EVENT_TAG", issue_codes(result))
        self.assertFalse(result["raw_acquisition"]["verified"])

    def test_manifest_paths_cannot_escape_input(self):
        f = self.fixture()
        f.write()
        m = f.get_manifest(0)
        m["files"]["../escape"] = {"sha256": "0" * 64, "bytes": 0}
        f.set_manifest(0, m)
        self.assertIn("INVALID_OR_UNREADABLE_EVIDENCE", issue_codes(f.run()))

    def test_exact_malformed_sentinel_is_unattributed_not_mapped_to_id_zero(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        malformed = ((1 << 64) - 1, (1 << 32) - 1, 0, 255, 8, 6, 900, 12, 31,
                     500 * NS, WALL + 100 * NS + OFFSET, 0, 0)
        f.events[1].extend([malformed] * 5)
        f.write()
        result = f.run()
        self.assertTrue(result["raw_acquisition"]["verified"])
        self.assertEqual(result["diagnostics"]["unattributed_wrong_payloads"], 5)
        self.assertEqual(result["diagnostics"]["phase"], "UNKNOWN")
        self.assertEqual(result["diagnostics"]["health_verdict"], "REJECT_HEALTH_UNATTRIBUTED")
        self.assertEqual(len(result["diagnostics"]["examples"]), 3)
        self.assertEqual(stream(result)["counts"]["wrong_responses"], 0)
        self.assertEqual(stream(result)["counts"]["unique_success"], 1)
        self.assertEqual(result["verdict"], "INCONCLUSIVE")
        # A near-sentinel must not turn a malformed ordinary event into a valid
        # diagnostic, or silently attribute it to a measured request.
        for field in ("id", "session", "phase", "direction", "result"):
            with self.subTest(field=field):
                bad = list(malformed)
                bad[FIELDS[field]] = 0 if field != "phase" else 2
                f.events[1] = [tuple(bad)]
                f.write()
                invalid = f.run()
                self.assertIn("INVALID_EVENT_TAG", issue_codes(invalid))
                self.assertFalse(invalid["raw_acquisition"]["verified"])

    def test_summary_crosscheck_does_not_trust_qualification_booleans(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.write()
        m = f.get_manifest(0)
        m["generator"] = [{"phase": 2, "planned": 1, "offered": 2}]
        m.update(generator_120k_qualified=True, environment_admitted=True)
        f.set_manifest(0, m)
        result = f.run()
        self.assertIn("GENERATOR_RAW_COUNT_MISMATCH", issue_codes(result))
        self.assertFalse(result["raw_acquisition"]["verified"])
        self.assertFalse(stream(result)["metrics"]["environment_admitted"])

    def test_valid_external_clock_forward_and_reverse_correction_not_rtt_half(self):
        f = self.fixture(rate_per_second=2, workload="bidirectional", sessions=1)
        f.success(0, direction=0, latency=2222, rtt=10_000)
        f.success(0, direction=1, latency=7777, rtt=99_000)
        f.write()
        result = f.run(clock=f.clock())
        self.assertTrue(result["clock"]["verified"])
        self.assertEqual(result["clock"]["residual_error_bound_ns"], 1000)
        self.assertEqual(stream(result, 2, 0)["latency_ns"]["one_way"]["p99_ns"], 2222)
        self.assertEqual(stream(result, 2, 1)["latency_ns"]["one_way"]["p99_ns"], 7777)
        self.assertEqual(stream(result, 2, 1)["latency_ns"]["schedule_latency"]["p99_ns"], 7797)
        self.assertEqual(result["actual_R5_execution"], "NOT_ESTABLISHED")
        self.assertEqual(result["verdict"], "INCONCLUSIVE")

    def test_same_host_common_epoch_forward_reverse_and_population_not_rtt_half(self):
        f = self.fixture(rate_per_second=4, workload="bidirectional", sessions=2)
        for direction in (0, 1):
            for ident in (0, 1):
                f.success(ident, direction=direction, latency=2222 + 5555 * direction, rtt=99_000)
        # Request and reply API returns may both follow the callback.
        f.mutate(0, lambda e: e[4] == 2, wall=WALL + 101 * NS)
        f.mutate(1, lambda e: e[4] == 4, wall=WALL + 101 * NS + OFFSET)
        f.same_host()
        result = f.run(same_host_monotonic=True)
        self.assertTrue(result["clock"]["verified"])
        self.assertEqual(result["clock"]["domain"], "linux-clock-monotonic")
        self.assertEqual(result["clock"]["residual_error_bound_ns"], 0)
        self.assertIsNone(result["clock"]["timestamp_overhead_bound_ns"])
        self.assertFalse(result["clock"]["before_and_after"])
        self.assertEqual(result["result_scope"], "R5-LOCAL_SINGLE_HOST_DIAGNOSTIC")
        for direction in (0, 1):
            s = stream(result, direction=direction)
            self.assertEqual(s["counts"]["unique_success"], 2)
            self.assertEqual(s["latency_ns"]["one_way"]["count"], 2)
            self.assertEqual(s["latency_ns"]["one_way"]["p99_ns"], 2222 + 5555 * direction)
            self.assertEqual(s["latency_ns"]["schedule_latency"]["p99_ns"], 2242 + 5555 * direction)
            self.assertTrue(s["windows"][0]["latency_ns"]["one_way"]["available"])
            self.assertEqual([x["latency_ns"]["one_way"]["count"] for x in s["per_session"]], [1, 1])
            self.assertFalse(s["metrics"]["environment_admitted"])
            self.assertFalse(s["metrics"]["generator_120k_qualified"])
            self.assertEqual(s["assessment"]["verdict"], "INCONCLUSIVE")
        self.assertEqual(result["actual_R5_execution"], "NOT_ESTABLISHED")
        self.assertEqual(result["performance_gate"], "DISABLED")
        self.assertEqual(result["verdict"], "INCONCLUSIVE")

    def test_same_host_requires_matching_valid_bounded_boot_ids(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.same_host()
        original = f.get_manifest(1)
        for boot in (None, "", "bad", "a" * 1000, "00000000-0000-0000-0000-000000000000",
                     "11234567-89ab-cdef-0123-456789abcdef"):
            with self.subTest(boot=boot):
                m = copy.deepcopy(original)
                if boot is None:
                    del m["clock"]["boot_id"]
                else:
                    m["clock"]["boot_id"] = boot
                f.set_manifest(1, m)
                result = f.run(same_host_monotonic=True)
                self.assertFalse(result["clock"]["verified"])
                self.assertIsNone(stream(result)["latency_ns"]["one_way"]["p99_ns"])
                self.assertEqual(result["verdict"], "INCONCLUSIVE")

    def test_same_host_requires_matching_nonempty_time_namespaces(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.same_host()
        original = f.get_manifest(0)
        for namespace in (None, "", "time:[4026531835]", "invalid"):
            with self.subTest(namespace=namespace):
                m = copy.deepcopy(original)
                m["clock"]["time_namespace"] = namespace
                f.set_manifest(0, m)
                result = f.run(same_host_monotonic=True)
                self.assertFalse(result["clock"]["verified"])
                self.assertEqual(result["verdict"], "INCONCLUSIVE")

    def test_same_host_scope_and_clock_declaration_are_strict(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.same_host()
        original = f.get_manifest(1)
        for key, value in (("scope", "local"), ("scope", None), ("clock", None),
                           ("domain", "unix-wall"), ("shared_host_clock", 1),
                           ("timestamp_field", "MonoNS"), ("utc_is_manifest_only", False)):
            with self.subTest(key=key, value=value):
                m = copy.deepcopy(original)
                (m if key in ("scope", "clock") else m["clock"])[key] = value
                f.set_manifest(1, m)
                result = f.run(same_host_monotonic=True)
                self.assertFalse(result["clock"]["verified"])
                self.assertFalse(stream(result)["latency_ns"]["one_way"]["available"])
                self.assertEqual(result["verdict"], "INCONCLUSIVE")

    def test_same_host_external_csv_conflict_is_inconclusive(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.same_host()
        result = f.run(same_host_monotonic=True, clock=f.clock())
        self.assertFalse(result["clock"]["verified"])
        self.assertIn("SAME_HOST_EXTERNAL_CLOCK_CONFLICT", {x["code"] for x in result["clock"]["issues"]})
        self.assertIsNone(stream(result)["metrics"]["one_way_p99_ns"])
        self.assertEqual(result["verdict"], "INCONCLUSIVE")

    def test_same_host_without_explicit_flag_has_no_one_way(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.same_host()
        result = f.run()
        self.assertFalse(result["clock"]["verified"])
        self.assertFalse(stream(result)["latency_ns"]["one_way"]["available"])
        self.assertIsNone(stream(result)["metrics"]["one_way_p99_ns"])

    def test_same_host_positive_ranges_shared_stamps_and_monotonic_chain(self):
        for kind, wall in ((3, WALL), (3, WALL + 100 * NS - 1), (4, WALL + 100 * NS + 10)):
            with self.subTest(kind=kind, wall=wall), tempfile.TemporaryDirectory(prefix="neta-r5-local-chain-") as temporary:
                f = Fixture(temporary, rate_per_second=1)
                f.success(0)
                f.mutate(1, lambda e: e[4] == kind, wall=wall + OFFSET)
                f.same_host()
                result = f.run(same_host_monotonic=True)
                self.assertFalse(result["clock"]["verified"])
                self.assertIsNone(stream(result)["latency_ns"]["one_way"]["p99_ns"])
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.same_host()
        # A claimed shared epoch with process-local MonoNS must not be used.
        raw = bytearray((f.a / "events.bin").read_bytes())
        row = list(r5.EVENT.unpack(raw[r5.HEADER.size:r5.HEADER.size + r5.EVENT.size]))
        row[FIELDS["mono"]] += 1
        raw[r5.HEADER.size:r5.HEADER.size + r5.EVENT.size] = r5.EVENT.pack(*row)
        (f.a / "events.bin").write_bytes(raw)
        m = f.get_manifest(0)
        m["files"] = f.manifest(0)["files"]
        f.set_manifest(0, m)
        self.assertFalse(f.run(same_host_monotonic=True)["clock"]["verified"])

    def test_same_host_cli_and_recorded_health_rejection_remain_scoped(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.same_host()
        artifacts = r5.ROOT / "artifacts"
        artifacts.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(prefix="r5-local-cli-test-", dir=artifacts) as temporary:
            output = Path(temporary) / "result.json"
            command = [sys.executable, "-I", "-B", str(Path(r5.__file__)), "--a", str(f.a), "--b", str(f.b),
                       "--same-host-monotonic", "--output", str(output)]
            completed = subprocess.run(command, capture_output=True, text=True, timeout=30)
            self.assertEqual(completed.returncode, 0, completed.stderr)
            result = json.loads(output.read_text())
            self.assertTrue(result["clock"]["verified"])
            self.assertEqual(result["verdict"], "INCONCLUSIVE")
            command[command.index("--output") + 1] = str(Path(temporary) / "conflict.json")
            completed = subprocess.run(command + ["--clock", str(f.clock())], capture_output=True, text=True, timeout=30)
            self.assertEqual(completed.returncode, 0, completed.stderr)
            self.assertFalse(json.loads((Path(temporary) / "conflict.json").read_text())["clock"]["verified"])
        with tempfile.TemporaryDirectory(prefix="neta-r5-local-health-") as temporary:
            rejected = Fixture(temporary, rate_per_second=1)
            rejected.rejected(0)
            rejected.same_host()
            self.assertEqual(rejected.run(same_host_monotonic=True)["verdict"], "REJECT_HEALTH")

    def test_invalid_clock_fields_bounds_gaps_and_bracketing(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.write()
        variants = [dict(error=50_001), dict(error=-1), dict(error="1.0"), dict(error="+1"),
                    dict(error="01"), dict(verified="false"), dict(verified="1"), dict(jump="true"),
                    dict(time=WALL), dict(offset=1 << 64)]
        for changes in variants:
            with self.subTest(changes=changes):
                result = f.run(clock=f.clock(**changes))
                self.assertFalse(result["clock"]["verified"])
                self.assertIsNone(stream(result)["latency_ns"]["one_way"]["p99_ns"])
                self.assertEqual(result["verdict"], "INCONCLUSIVE")
        path = f.clock()
        lines = path.read_text().splitlines()
        # Only endpoints with a many-second gap are not a valid witness.
        path.write_text("\n".join((lines[0], lines[1], lines[-1])) + "\n")
        self.assertFalse(f.run(clock=path)["clock"]["verified"])
        # Frequent witnesses but no before bracket.
        path = f.clock()
        lines = path.read_text().splitlines()
        path.write_text("\n".join([lines[0]] + [line for line in lines[1:] if int(line.split(',')[0]) >= WALL + 101 * NS]) + "\n")
        self.assertFalse(f.run(clock=path)["clock"]["verified"])

    def test_clock_piecewise_inverse_and_fractional_rounding_bound(self):
        path = self.path / "drifting-clock.csv"
        path.write_text("time_a_ns,offset_b_minus_a_ns,residual_error_bound_ns,verified,jump\n"
                        "0,10,100,true,false\n10,12,100,true,false\n20,14,100,true,false\n")
        witness = r5.ClockWitness(path, self.path, [[1, 19], [11, 33]])
        self.addCleanup(witness.close)
        self.assertTrue(witness.valid)
        self.assertEqual(witness.to_a(1, 16), 5)
        self.assertEqual(witness.to_a(1, 17), 5)
        self.assertEqual(witness.output()["residual_error_bound_ns"], 101)
        self.assertEqual(witness.to_a(0, 17), 17)

    def test_clock_at_exact_residual_limit_constant_offset_is_valid(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.write()
        result = f.run(clock=f.clock(error=50_000))
        self.assertTrue(result["clock"]["verified"])
        self.assertEqual(result["clock"]["residual_error_bound_ns"], 50_000)

    def test_negative_corrected_latency_invalidates_all_clock_tails(self):
        f = self.fixture(rate_per_second=2)
        f.success(0)
        f.success(1, latency=-10)
        f.write()
        result = f.run(clock=f.clock())
        self.assertFalse(result["clock"]["verified"])
        self.assertFalse(stream(result)["latency_ns"]["one_way"]["available"])
        self.assertIsNone(stream(result)["metrics"]["one_way_p99_ns"])
        self.assertEqual(stream(result)["latency_ns"]["one_way"]["count"], 1)  # explicitly unavailable partial samples

    def test_temporary_sort_outside_evidence_and_cleaned(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.write()
        result = f.run(temp_root=f.a)
        self.assertIn("INVALID_OR_UNREADABLE_EVIDENCE", issue_codes(result))
        scratch = self.path / "scratch"
        scratch.mkdir()
        result = f.run(temp_root=scratch)
        self.assertTrue(result["external_sort"]["temporary_files_outside_evidence"])
        self.assertEqual(list(scratch.iterdir()), [])
        self.assertEqual(sorted(p.name for p in f.a.iterdir()), ["events.bin", "manifest.json", "resources.csv"])

    def test_bounded_options(self):
        f = self.fixture().write()
        for kwargs in ({"chunk_records": 0}, {"chunk_records": r5.MAX_CHUNK_RECORDS + 1},
                       {"chunk_records": True}, {"fan_in": 1}, {"fan_in": r5.MAX_FAN_IN + 1}):
            with self.subTest(kwargs=kwargs), self.assertRaises(ValueError):
                r5.reconcile(f.a, f.b, **kwargs)

    def test_issue_examples_bounded_for_many_duplicate_events(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        for _ in range(75):
            f.event(0, 5)
        f.write()
        result = f.run()
        self.assertEqual(stream(result)["counts"]["duplicate_responses"], 75)
        self.assertTrue(all(len(item["examples"]) <= 3 for item in result["issues"]))

    def test_cli_isolated_python_new_artifact_only_no_overwrite(self):
        f = self.fixture(rate_per_second=1)
        f.success(0)
        f.write()
        artifacts = r5.ROOT / "artifacts"
        artifacts.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(prefix="r5-reconcile-cli-test-", dir=artifacts) as temporary:
            output = Path(temporary) / "result.json"
            command = [sys.executable, "-I", "-B", str(Path(r5.__file__)), "--a", str(f.a), "--b", str(f.b),
                       "--output", str(output), "--chunk-records", "1", "--fan-in", "2"]
            first = subprocess.run(command, capture_output=True, text=True, timeout=30)
            self.assertEqual(first.returncode, 0, first.stderr)
            data = output.read_bytes()
            self.assertEqual(json.loads(data)["actual_R5_execution"], "NOT_ESTABLISHED")
            second = subprocess.run(command, capture_output=True, text=True, timeout=30)
            self.assertNotEqual(second.returncode, 0)
            self.assertEqual(output.read_bytes(), data)
            bad = command[:]
            bad[bad.index("--output") + 1] = str(self.path / "outside.json")
            self.assertNotEqual(subprocess.run(bad, capture_output=True, timeout=30).returncode, 0)


if __name__ == "__main__":
    unittest.main()
