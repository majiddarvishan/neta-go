#!/usr/bin/env python3
"""Reconcile supplied D-078 recorder files, without admitting an R5 laboratory.

Input contract: A is client, B is server; schema-1 manifest.json names events.bin
and resources.csv by SHA256 and byte length. events.bin has <8sII header
(NETAR5EV, 1, 64) and <QIBBBBQIIqqqq records. IDs and sessions are ZERO based;
IDs restart for each phase/direction, session = ID % sessions. PlanNS is the
source host's monotonic planned time, never an internal admission timestamp.
Admission is a public API return; Aux=1 denotes ambiguous Sync classification.
Disconnect Aux=1 denotes an intentional shutdown, Aux=-1 an internal-error
observation, and Aux=0 a close whose timing must be checked before attribution.
Kind8 is valid only as the unidentifiable malformed-payload sentinel (ID uint64
max, session uint32 max, phase 0, direction 255, result Wrong=6). It is a global
health observation with UNKNOWN phase, never silently attributed to request 0.

Config rate_per_second is aggregate across directions. workload=bidirectional
uses half the rate in each direction and permits role-local config.direction
0 on A / 1 on B; all other config fields must match. Otherwise direction is
0/forward, 1/reverse, or a common bidirectional string. Durations are integer ns.

Output schema 1: inputs + raw_acquisition (bytes/counters only), issues, clock,
and streams (separate phase/direction). Each stream has counts, metrics usable
as supplied arithmetic inputs to r5_assess, assessment, per_second, per_session,
and 300-second windows with the same counts/latency_ns distributions. Quantiles
are exact nearest ranks p50/p99/p999/max in ns, not averages of session tails.
Window assignment is the original zero-based ID schedule, checked against source
PlanNS when available; drain completions stay in that window. Missing events do
not establish network loss. An empty/unavailable distribution has null tails.

Clock CSV: time_a_ns,offset_b_minus_a_ns,residual_error_bound_ns,verified,jump.
Strict integer fields, verified=true, jump=false, increasing samples no more
than 1 s apart, bracketing offers/handlers within 1 s, E <= 50 us. The supplied
bound must cover interpolation and timestamp errors between witnesses. B wall
samples are mapped to A by piecewise-linear inversion, never by RTT/2. Fractional
integer conversion adds 1 ns conservatively to E. Witness validity here is
syntactic/arithmetic, NOT independent verification of physical synchronization.
With --same-host-monotonic, matching single-host manifests instead declare a common
Linux CLOCK_MONOTONIC epoch in MonoNS/WallNS/PlanNS. Identity mapping has zero
domain-conversion error only, not zero timestamp overhead or PTP qualification.

Memory is O(chunk_records + fan_in + configured sessions/time buckets), not
O(requests). Events and latency samples use fixed-record external sorts, with
multi-pass fan-in-limited merges (fan_in input files, one output, and a constant
clock-index handle); only one ID group is reduced at a time.
Disk use is substantial (all raw events plus one sample per metric); temporary
files must be OUTSIDE both evidence directories. No large-load execution is
implied by synthetic tests. CLI output is a new, exclusive artifacts/ file.
"""

import argparse
import collections
import csv
import hashlib
import importlib.util
import itertools
import json
from pathlib import Path
import re
import struct
import sys
import tempfile
import heapq

ROOT = Path(__file__).resolve().parents[2]
EVENT = struct.Struct("<QIBBBBQIIqqqq")
HEADER = struct.Struct("<8sII")
SORT_EVENT = struct.Struct("<BQIBBBBQIIqqqq")  # host byte then on-disk event
SAMPLE = struct.Struct("<BBBqII")  # phase, direction, metric, value, session, window
CLOCK = struct.Struct("<qqq")  # A wall, B wall, residual bound
SECOND = 1_000_000_000
WINDOW = 300 * SECOND
MAX_CHUNK_RECORDS = 250_000
DEFAULT_CHUNK_RECORDS = 100_000
MAX_FAN_IN = 128
MAX_SESSIONS = 100
MAX_DURATION_NS = 7200 * SECOND
MAX_PLANNED = 720_000_000
KINDS = {1: "offer", 2: "admission", 3: "handler", 4: "reply", 5: "completion", 6: "disconnect", 7: "unoffered"}
METRICS = {1: "injection_lag", 2: "rtt", 3: "one_way", 4: "schedule_latency"}
COUNT_KEYS = (
    "planned", "offered", "unoffered", "accepted", "direct_rejects", "unique_success",
    "busy", "timeouts", "status_errors", "other_final_errors", "without_result",
    "definite_request_losses", "definite_response_losses", "wrong_responses",
    "duplicate_responses", "duplicate_requests", "unexpected_disconnects",
    "intentional_disconnects", "ambiguous_disconnects", "internal_errors",
    "accepted_without_handler", "reply_without_completion", "completion_ids",
    "admission_ok_events", "admission_reject_events", "completion_events",
    "sync_admission_ambiguous", "unclassified_sync_returns", "unclassified_results",
    "explicit_unoffered", "duplicate_events", "identity_mismatches", "local_mapping_mismatches",
)
INTEGER_RE = re.compile(r"-?(?:0|[1-9][0-9]*)\Z")
SHA_RE = re.compile(r"[0-9a-f]{64}\Z")


def integer(value, minimum=0):
    return isinstance(value, int) and not isinstance(value, bool) and value >= minimum


class EvidenceError(ValueError):
    pass


class Issues:
    """Fixed issue vocabulary and bounded examples, never a list of bad IDs."""
    def __init__(self):
        self.counts = collections.Counter()
        self.examples = {}

    def add(self, code, detail=""):
        self.counts[code] += 1
        examples = self.examples.setdefault(code, [])
        if detail and len(examples) < 3:
            examples.append(str(detail)[:400])

    def output(self):
        return [{"code": code, "count": n, "examples": self.examples[code]}
                for code, n in sorted(self.counts.items())]


def _event_key(row):
    return row[3], row[4], row[1], row[5], row[0]


class ExternalSort:
    """Fixed-size binary runs. Run names are generated, not retained in a list."""
    def __init__(self, directory, name, record, chunk_records, fan_in, key=None):
        if not integer(chunk_records, 1) or chunk_records > MAX_CHUNK_RECORDS:
            raise ValueError(f"chunk_records must be 1..{MAX_CHUNK_RECORDS}")
        if not integer(fan_in, 2) or fan_in > MAX_FAN_IN:
            raise ValueError(f"fan_in must be 2..{MAX_FAN_IN}")
        self.directory, self.name, self.record = Path(directory), name, record
        self.chunk_records, self.fan_in, self.key = chunk_records, fan_in, key
        self.buffer = []
        self.runs = 0
        self.level = 0
        self.finished = False
        self.stats = {"records": 0, "initial_runs": 0, "merge_passes": 0,
                      "max_buffer_records": 0, "max_merge_inputs": 0}

    def path(self, level, number):
        return self.directory / f"{self.name}-{level}-{number:012d}.bin"

    def add(self, row):
        if self.finished:
            raise RuntimeError("sort already finished")
        self.buffer.append(row)
        self.stats["records"] += 1
        self.stats["max_buffer_records"] = max(self.stats["max_buffer_records"], len(self.buffer))
        if len(self.buffer) >= self.chunk_records:
            self.flush()

    def flush(self):
        if not self.buffer:
            return
        self.buffer.sort(key=self.key)
        with self.path(0, self.runs).open("xb") as stream:
            for row in self.buffer:
                stream.write(self.record.pack(*row))
        self.buffer.clear()
        self.runs += 1

    def _read(self, stream):
        raw = stream.read(self.record.size)
        if not raw:
            return None
        if len(raw) != self.record.size:
            raise EvidenceError("internal temporary sort run is truncated")
        return self.record.unpack(raw)

    def finish(self):
        if self.finished:
            return
        self.flush()
        self.stats["initial_runs"] = self.runs
        while self.runs > 1:
            next_runs = 0
            for start in range(0, self.runs, self.fan_in):
                inputs = []
                try:
                    stop = min(start + self.fan_in, self.runs)
                    for n in range(start, stop):
                        inputs.append(self.path(self.level, n).open("rb"))
                    self.stats["max_merge_inputs"] = max(self.stats["max_merge_inputs"], len(inputs))
                    heap = []
                    for i, stream in enumerate(inputs):
                        row = self._read(stream)
                        if row is not None:
                            heapq.heappush(heap, ((self.key(row) if self.key else row), i, row))
                    with self.path(self.level + 1, next_runs).open("xb") as output:
                        while heap:
                            _, i, row = heapq.heappop(heap)
                            output.write(self.record.pack(*row))
                            row = self._read(inputs[i])
                            if row is not None:
                                heapq.heappush(heap, ((self.key(row) if self.key else row), i, row))
                finally:
                    for stream in inputs:
                        stream.close()
                for n in range(start, stop):
                    self.path(self.level, n).unlink()
                next_runs += 1
            self.runs = next_runs
            self.level += 1
            self.stats["merge_passes"] += 1
        self.finished = True

    def rows(self):
        self.finish()
        if self.runs:
            with self.path(self.level, 0).open("rb") as stream:
                while True:
                    row = self._read(stream)
                    if row is None:
                        break
                    yield row


def _json_no_duplicates(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise EvidenceError(f"duplicate JSON key {key!r}")
        result[key] = value
    return result


def _load_manifest(directory, role):
    path = directory / "manifest.json"
    with path.open("rb") as stream:
        raw = stream.read(4 * 1024 * 1024 + 1)
    if len(raw) > 4 * 1024 * 1024:
        raise EvidenceError("manifest exceeds 4 MiB limit")
    data = json.loads(raw, object_pairs_hook=_json_no_duplicates,
                      parse_constant=lambda value: (_ for _ in ()).throw(EvidenceError("nonfinite JSON value")))
    if not isinstance(data, dict) or type(data.get("schema")) is not int or data["schema"] != 1:
        raise EvidenceError("manifest schema must be integer 1")
    if data.get("role") != role:
        raise EvidenceError(f"{directory}: role must be {role}; dryrun is separate evidence")
    if not isinstance(data.get("run_id"), str) or not data["run_id"] or len(data["run_id"]) > 256:
        raise EvidenceError("nonempty bounded run_id required")
    if not isinstance(data.get("implementation"), str) or not data["implementation"]:
        raise EvidenceError("implementation identity required")
    if not isinstance(data.get("config"), dict):
        raise EvidenceError("config object required")
    recorder = data.get("recorder")
    required = ("attempted", "recorded", "dropped", "write_errors", "queue_high_water")
    if not isinstance(recorder, dict) or any(not integer(recorder.get(key)) for key in required):
        raise EvidenceError("recorder counters must be nonnegative integers")
    files = data.get("files")
    if not isinstance(files, dict) or not {"events.bin", "resources.csv"} <= files.keys() or len(files) > 128:
        raise EvidenceError("files must include events.bin and resources.csv (at most 128 entries)")
    for name, metadata in files.items():
        relative = Path(name)
        if relative.is_absolute() or ".." in relative.parts or not relative.parts:
            raise EvidenceError("manifest file path must stay in evidence directory")
        resolved = (directory / relative).resolve()
        if not resolved.is_relative_to(directory) or resolved == directory:
            raise EvidenceError("manifest file path escapes evidence directory")
        if (not isinstance(metadata, dict) or not integer(metadata.get("bytes")) or
                not isinstance(metadata.get("sha256"), str) or not SHA_RE.fullmatch(metadata["sha256"])):
            raise EvidenceError("manifest file entries require bytes and lowercase SHA256")
    return data, {"directory": str(directory), "manifest_sha256": hashlib.sha256(raw).hexdigest(),
                  "manifest_bytes": len(raw), "role": role, "files": {}}


def _configuration(a, b):
    if a["run_id"] != b["run_id"]:
        raise EvidenceError("run_id mismatch")
    if a["implementation"] != b["implementation"]:
        raise EvidenceError("implementation mismatch")
    ca, cb = a["config"], b["config"]
    required = ("sessions", "rate_per_second", "duration_ns", "warmup_ns", "drain_ns", "mode", "workload", "direction")
    if any(key not in ca or key not in cb for key in required):
        raise EvidenceError("missing immutable config field")
    comparable_a, comparable_b = dict(ca), dict(cb)
    if ca["workload"] == cb["workload"] == "bidirectional":
        if (type(ca["direction"]) is not int or ca["direction"] != 0 or
                type(cb["direction"]) is not int or cb["direction"] != 1):
            raise EvidenceError("bidirectional role-local directions must be A=0, B=1")
        comparable_a.pop("direction")
        comparable_b.pop("direction")
        directions = (0, 1)
    else:
        value = ca["direction"]
        if type(value) is int and value in (0, 1):
            directions = (value,)
        elif value in ("forward", "A->B"):
            directions = (0,)
        elif value in ("reverse", "B->A"):
            directions = (1,)
        elif value in ("both", "bidirectional"):
            directions = (0, 1)
        else:
            raise EvidenceError("unknown config.direction")
    if json.dumps(comparable_a, sort_keys=True, separators=(",", ":")) != json.dumps(comparable_b, sort_keys=True, separators=(",", ":")):
        # JSON true/1/1.0 must not compare equal just because Python does.
        raise EvidenceError("immutable config mismatch")
    if not integer(ca["sessions"], 1) or ca["sessions"] > MAX_SESSIONS:
        raise EvidenceError(f"sessions must be 1..{MAX_SESSIONS}")
    if not integer(ca["rate_per_second"], 1):
        raise EvidenceError("rate_per_second must be positive integer")
    for name in ("duration_ns", "warmup_ns"):
        if not integer(ca[name]) or ca[name] > MAX_DURATION_NS:
            raise EvidenceError("duration/warmup must be integer ns in 0..7200 seconds")
        if ca["rate_per_second"] * ca[name] // SECOND > MAX_PLANNED:
            raise EvidenceError("phase exceeds 720 million planned requests")
    if not ca["duration_ns"] or not integer(ca["drain_ns"]):
        raise EvidenceError("positive duration and nonnegative drain ns required")
    if not isinstance(ca["mode"], str) or not isinstance(ca["workload"], str):
        raise EvidenceError("mode and workload must be strings")
    return ca, directions


def _acquire(directory, manifest, metadata, host, sorter, raw_issues, ranges, disconnects, diagnostics):
    observed = 0
    for name, expected in manifest["files"].items():
        digest, length = hashlib.sha256(), 0
        events = name == "events.bin"
        header_ok = False
        try:
            with (directory / name).open("rb") as stream:
                if events:
                    raw = stream.read(HEADER.size)
                    digest.update(raw)
                    length += len(raw)
                    header_ok = len(raw) == HEADER.size and HEADER.unpack(raw) == (b"NETAR5EV", 1, EVENT.size)
                    if not header_ok:
                        raw_issues.add("INVALID_EVENT_HEADER", host)
                # Blocks are bounded even when chunk_records=1. Hash the exact bytes
                # which are decoded; no separate hash/read race for events.bin.
                while True:
                    block = stream.read(EVENT.size * 4096 if events else 1024 * 1024)
                    if not block:
                        break
                    digest.update(block)
                    length += len(block)
                    if events and header_ok:
                        complete = len(block) - len(block) % EVENT.size
                        for raw_event in struct.iter_unpack(EVENT.format, block[:complete]):
                            observed += 1
                            ident, session, phase, direction, kind, result = raw_event[:6]
                            if (kind == 8 and ident == (1 << 64) - 1 and session == (1 << 32) - 1 and
                                    phase == 0 and direction == 255 and result == 6):
                                diagnostics["unattributed_wrong_payloads"] += 1
                                if len(diagnostics["examples"]) < 3:
                                    diagnostics["examples"].append({"host": "a" if host == 0 else "b",
                                                                    "bytes": raw_event[8], "connection": raw_event[6],
                                                                    "sequence": raw_event[7], "mono_ns": raw_event[9],
                                                                    "wall_ns": raw_event[10]})
                                continue
                            if phase not in (1, 2) or direction not in (0, 1) or kind not in KINDS or result not in range(7):
                                raw_issues.add("INVALID_EVENT_TAG", f"host={host} id={ident}")
                                continue
                            sorter.add((host,) + raw_event)
                            if kind == 6:
                                disconnects.write(SORT_EVENT.pack(host, *raw_event))
                            if kind in (1, 3):
                                wall = raw_event[10]
                                bound = ranges[host]
                                bound[0] = wall if bound[0] is None else min(bound[0], wall)
                                bound[1] = wall if bound[1] is None else max(bound[1], wall)
                        if complete != len(block):
                            raw_issues.add("TRUNCATED_EVENT", f"host={host} trailing={len(block)-complete}")
        except OSError as error:
            raw_issues.add("INPUT_READ_ERROR", f"{name}: {error}")
        actual = {"sha256": digest.hexdigest(), "bytes": length}
        metadata["files"][name] = actual
        if actual != {"sha256": expected["sha256"], "bytes": expected["bytes"]}:
            raw_issues.add("FILE_DIGEST_OR_LENGTH_MISMATCH", f"host={host} {name}")
    recorder = manifest["recorder"]
    if manifest.get("error"):
        raw_issues.add("MANIFEST_EXECUTION_ERROR", f"host={host} {manifest['error']}")
    lifecycle = manifest.get("lifecycle", {})
    if not isinstance(lifecycle, dict):
        raw_issues.add("LIFECYCLE_EVIDENCE_INVALID", host)
    else:
        for name in ("stop", "wait_callbacks"):
            record = lifecycle.get(name, {})
            if not isinstance(record, dict) or record.get("error"):
                raw_issues.add("LIFECYCLE_EVIDENCE_INVALID", f"host={host} {name}")
    metadata["recorder"] = recorder
    metadata["observed_event_records"] = observed
    if observed != recorder["recorded"]:
        raw_issues.add("RECORDER_RECORDED_COUNT_MISMATCH", f"host={host} observed={observed}")
    if recorder["attempted"] != recorder["recorded"] + recorder["dropped"]:
        raw_issues.add("RECORDER_ATTEMPTS_NOT_RECONCILED", host)
    if recorder["dropped"] or recorder["write_errors"]:
        raw_issues.add("RECORDER_DROPS_OR_WRITE_ERRORS", host)


class SameHostClockWitness:
    """Manifest-declared Linux common epoch; not environment/clock provenance."""
    def __init__(self, a, b, ranges, external_clock=None):
        self.valid, self.error, self.reasons = True, 0, Issues()
        self.metadata = {
            "available": True, "domain": "linux-clock-monotonic", "boot_id": None, "time_namespace": None,
            "timestamp_field": "WallNS", "before_and_after": False,
            "max_sample_gap_ns": None, "timestamp_overhead_bound_ns": None,
            "error_bound_scope": "clock-domain identity mapping only; timestamp overhead is not bounded",
            "scope": "R5-LOCAL Linux same-host common clock only; manifest observations, not physical host, PTP, generator or environment admission",
            "observed_event_ranges_ns": {host: {"first": low, "last": high}
                                         for host, (low, high) in zip(("a", "b"), ranges)},
        }
        if external_clock is not None:
            self.invalidate("SAME_HOST_EXTERNAL_CLOCK_CONFLICT", "--clock cannot accompany --same-host-monotonic")
        identities = []
        for host, manifest in zip(("a", "b"), (a, b)):
            metadata = manifest.get("clock")
            if manifest.get("scope") != "single-host" or not isinstance(metadata, dict):
                self.invalidate("SAME_HOST_CLOCK_METADATA_INVALID", host)
                continue
            boot, namespace = metadata.get("boot_id"), metadata.get("time_namespace")
            if (not isinstance(boot, str) or not re.fullmatch(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", boot) or
                    boot == "00000000-0000-0000-0000-000000000000" or
                    not isinstance(namespace, str) or not re.fullmatch(r"time:\[[1-9][0-9]{0,19}\]", namespace) or
                    metadata.get("domain") != "linux-clock-monotonic" or
                    metadata.get("shared_host_clock") is not True or
                    metadata.get("timestamp_field") != "WallNS" or metadata.get("utc_is_manifest_only") is not True):
                self.invalidate("SAME_HOST_CLOCK_METADATA_INVALID", host)
                continue
            identities.append((boot, namespace))
        if len(identities) == 2 and identities[0] == identities[1]:
            self.metadata.update(boot_id=identities[0][0], time_namespace=identities[0][1])
        else:
            self.invalidate("SAME_HOST_CLOCK_METADATA_INVALID", "matching valid boot IDs and time namespaces required")
        if any(low is None or high is None or low <= 0 or high < low for low, high in ranges):
            self.invalidate("SAME_HOST_CLOCK_RANGE_INVALID", "positive offers/handlers required on both hosts")

    def to_a(self, host, timestamp):
        if not self.valid or host not in (0, 1) or not 0 < timestamp < (1 << 63):
            raise EvidenceError("same-host monotonic clock unavailable or timestamp invalid")
        return timestamp

    def invalidate(self, code, detail=""):
        self.valid = False
        self.reasons.add(code, detail)

    def output(self):
        return {**self.metadata, "verified": self.valid,
                "residual_error_bound_ns": self.error if self.valid else None,
                "issues": self.reasons.output()}

    def close(self):
        pass


class ClockWitness:
    """Disk indexed clock samples; no unbounded CSV/sample list in heap."""
    def __init__(self, path, temporary, ranges):
        self.stream = None
        self.cache = collections.OrderedDict()
        self.endpoints = None
        self.bracket = None
        self.count = 0
        self.error = 0
        self.max_gap = 0
        self.valid = False
        self.reasons = Issues()
        self.metadata = {"available": path is not None, "verified": False, "before_and_after": False,
                         "residual_error_bound_ns": None, "max_sample_gap_ns": None,
                         "scope": "external witness arithmetic only; physical clock verification remains pending"}
        if path is None:
            self.reasons.add("CLOCK_WITNESS_MISSING")
            return
        digest = hashlib.sha256()
        binary = Path(temporary) / "clock-index.bin"
        try:
            with Path(path).open("rb") as source, binary.open("xb") as dest:
                def lines():
                    while True:
                        raw = source.readline(4097)
                        if not raw:
                            break
                        digest.update(raw)
                        if len(raw) > 4096:
                            raise EvidenceError("clock line exceeds 4096 bytes")
                        yield raw.decode("utf-8")
                reader = csv.DictReader(lines(), strict=True)
                names = ["time_a_ns", "offset_b_minus_a_ns", "residual_error_bound_ns", "verified", "jump"]
                if reader.fieldnames is None or sorted(reader.fieldnames) != sorted(names):
                    raise EvidenceError("clock CSV requires exactly the five named columns")
                previous = None
                for row in reader:
                    if None in row or any(row.get(name) is None for name in names):
                        raise EvidenceError("clock CSV row width mismatch")
                    values = [row[name] for name in names[:3]]
                    if any(not INTEGER_RE.fullmatch(value) for value in values):
                        raise EvidenceError("clock values must be strict decimal integers")
                    a, offset, error = map(int, values)
                    b = a + offset
                    if row["verified"] != "true" or row["jump"] != "false":
                        raise EvidenceError("clock requires verified=true and jump=false")
                    if error < 0 or error > 50_000 or any(not -(1 << 63) <= value < (1 << 63) for value in (a, b)):
                        raise EvidenceError("clock bound/range invalid")
                    if previous is not None:
                        gap = a - previous[0]
                        if gap <= 0 or b <= previous[1] or gap > SECOND:
                            raise EvidenceError("clock timestamps must increase without gaps over one second")
                        self.max_gap = max(self.max_gap, gap)
                    dest.write(CLOCK.pack(a, b, error))
                    self.count += 1
                    self.error = max(self.error, error)
                    previous = a, b
            if self.count < 2:
                raise EvidenceError("at least two bracketing clock samples required")
            self.stream = binary.open("rb")
            self.endpoints = self.read(0), self.read(self.count - 1)
            self.valid = True
            any_range = False
            for host, (low, high) in enumerate(ranges):
                if low is None:
                    continue
                any_range = True
                # Both source offers and receiver handlers must be bracketed.
                # to_a checks enclosing endpoints; the <=1s maximum sample gap
                # also bounds the nearest before/after witnesses. Extra witness
                # rows long before/after the run are harmless.
                self.to_a(host, low)
                self.to_a(host, high)
            if not any_range:
                raise EvidenceError("no offers/handlers establish clock coverage")
            self.metadata["before_and_after"] = True
        except (OSError, ValueError, UnicodeError, csv.Error, struct.error) as error:
            self.invalidate("CLOCK_WITNESS_INVALID", error)
        self.metadata["sha256"] = digest.hexdigest()
        self.metadata["samples"] = self.count

    def read(self, index):
        if index in self.cache:
            self.cache.move_to_end(index)
            return self.cache[index]
        self.stream.seek(index * CLOCK.size)
        raw = self.stream.read(CLOCK.size)
        if len(raw) != CLOCK.size:
            raise EvidenceError("clock temporary index truncated")
        sample = CLOCK.unpack(raw)
        self.cache[index] = sample
        if len(self.cache) > 128:
            self.cache.popitem(last=False)
        return sample

    def to_a(self, host, timestamp):
        if not self.valid:
            raise EvidenceError("clock is unavailable")
        column = 0 if host == 0 else 1
        low, high = 0, self.count - 1
        first, last = self.endpoints
        if timestamp < first[column] or timestamp > last[column]:
            raise EvidenceError("event outside clock brackets")
        if host == 0:
            return timestamp
        # Consecutive IDs normally share a clock segment. Keep one segment and
        # a fixed 128-node index cache, never the whole witness in memory.
        if self.bracket is not None and self.bracket[0][1] <= timestamp <= self.bracket[1][1]:
            first, last = self.bracket
        else:
            while high - low > 1:
                mid = (low + high) // 2
                sample = self.read(mid)
                if sample[column] <= timestamp:
                    low, first = mid, sample
                else:
                    high, last = mid, sample
            self.bracket = first, last
        numerator = (timestamp - first[1]) * (last[0] - first[0])
        denominator = last[1] - first[1]
        if numerator % denominator:
            bound = max(self.error, max(first[2], last[2]) + 1)
            if bound > 50_000:
                raise EvidenceError("clock integer rounding exceeds 50 us residual bound")
            self.error = bound
        return first[0] + numerator // denominator

    def invalidate(self, code, detail=""):
        self.valid = False
        self.reasons.add(code, detail)

    def output(self):
        result = dict(self.metadata)
        result.update(verified=self.valid,
                      residual_error_bound_ns=self.error if self.valid else None,
                      max_sample_gap_ns=self.max_gap if self.count > 1 else None,
                      issues=self.reasons.output())
        return result

    def close(self):
        if self.stream is not None:
            self.stream.close()


def _empty_counts(planned=0):
    result = dict.fromkeys(COUNT_KEYS, 0)
    result["planned"] = planned
    return result


class Distribution:
    """Counts and rank cursors only; values arrive in externally sorted order."""
    def __init__(self):
        self.count = 0
        self.position = 0
        self.values = {"p50_ns": None, "p99_ns": None, "p999_ns": None, "max_ns": None}
        self.ranks = None

    def consume(self, value):
        if self.ranks is None:
            self.ranks = {"p50_ns": (self.count + 1) // 2,
                          "p99_ns": (self.count * 99 + 99) // 100,
                          "p999_ns": (self.count * 999 + 999) // 1000,
                          "max_ns": self.count}
        self.position += 1
        for key, rank in self.ranks.items():
            if rank == self.position:
                self.values[key] = value

    def output(self, available=True):
        return {"available": bool(available and self.count), "count": self.count,
                **(self.values if available else dict.fromkeys(self.values))}


class Bucket:
    def __init__(self, planned=0):
        self.counts = _empty_counts(planned)
        self.distributions = {name: Distribution() for name in METRICS.values()}

    def output(self, clock_valid, duration_ns=None):
        result = {"counts": self.counts,
                  "latency_ns": {name: dist.output(clock_valid if name in ("one_way", "schedule_latency") else True)
                                 for name, dist in self.distributions.items()}}
        if duration_ns is not None:
            result["rates_per_second"] = {key: self.counts[key] * SECOND / duration_ns if duration_ns else None
                                          for key in ("planned", "offered", "accepted", "unique_success")}
        return result


class Stream:
    def __init__(self, phase, direction, config, directions, samples, issues):
        self.phase, self.direction, self.config = phase, direction, config
        self.duration = config["warmup_ns"] if phase == 1 else config["duration_ns"]
        self.rate = config["rate_per_second"]
        self.denominator = SECOND * len(directions)
        self.planned = self.rate * self.duration // self.denominator
        self.samples, self.issues = samples, issues
        self.full = Bucket(self.planned)
        self.sessions = [Bucket(self.planned // config["sessions"] + (s < self.planned % config["sessions"]))
                         for s in range(config["sessions"])]
        self.windows = []
        self.window_sessions = []
        for start in range(0, self.duration, WINDOW):
            first = min(self.planned, (start * self.rate + self.denominator - 1) // self.denominator)
            stop = min(self.planned, (min(start + WINDOW, self.duration) * self.rate + self.denominator - 1) // self.denominator)
            self.windows.append(Bucket(stop - first))
            # Number of ordinals in [first,stop) with each session residue.
            self.window_sessions.append([Bucket((stop + config["sessions"] - 1 - s) // config["sessions"] -
                                                (first + config["sessions"] - 1 - s) // config["sessions"])
                                         for s in range(config["sessions"])])
        self.seconds = [{"planned": min(self.planned, ((i + 1) * SECOND * self.rate + self.denominator - 1) // self.denominator) -
                                    min(self.planned, (i * SECOND * self.rate + self.denominator - 1) // self.denominator),
                         "offered": 0, "unique_success": 0}
                        for i in range((self.duration + SECOND - 1) // SECOND)]
        self.start = None
        self.last_offer = None
        self.last_result = None
        self.first_offer = None
        self.first_offer_wall = None
        self.last_result_wall = None
        self.receiver_first = None
        self.receiver_last = None
        self.offered_after = self.completed_after = self.offered_before = self.completed_before = 0
        self.anomalies = collections.Counter()

    def buckets(self, session, window):
        return (self.full, self.sessions[session], self.windows[window], self.window_sessions[window][session])

    def add_sample(self, metric, value, session, window):
        if not 0 <= value < (1 << 63):
            self.problem("INVALID_LATENCY_SAMPLE", f"metric={metric}")
            return
        for bucket in self.buckets(session, window):
            bucket.distributions[METRICS[metric]].count += 1
        self.samples.add((self.phase, self.direction, metric, value, session, window))

    def problem(self, code, detail=""):
        self.anomalies[code] += 1
        self.issues.add(code, f"phase={self.phase} dir={self.direction} {detail}")

    def arrival(self, name, timestamp):
        if self.start is None:
            return
        delta = timestamp - self.start
        if delta < 0:
            if name == "offered":
                self.offered_before += 1
            else:
                self.completed_before += 1
            self.problem("ARRIVAL_BEFORE_PHASE_START", name)
        elif delta >= self.duration:
            if name == "offered":
                self.offered_after += 1
            else:
                self.completed_after += 1
        else:
            self.seconds[delta // SECOND][name] += 1

    def reduce(self, ident, rows, clock):
        # One constant-size state per ID, even for arbitrarily many duplicates.
        numbers = collections.Counter()
        first = {}
        errors = None
        wrong = mapping_wrong = identity_wrong = False
        source_mapping = [0, 0]
        receiver_mapping = [0, 0]
        source = self.direction
        valid_id = ident < self.planned
        expected_session = ident % self.config["sessions"]
        window = min(len(self.windows) - 1, (ident * self.denominator // self.rate) // WINDOW) if self.windows else 0
        source_reject = False
        source_accept = False
        sync = False
        plan_reference = None
        plan_wrong = False
        for row in rows:
            host, _, session, _, _, kind, result, connection, sequence, size, mono, wall, plan, aux = row
            if kind == 6:
                # Classified from a bounded disk spool after all activity bounds
                # are known, not from ID order or callback ordering.
                continue
            expected_host = source if kind in (1, 2, 5, 7) else 1 - source
            if host != expected_host:
                identity_wrong = True
                self.problem("EVENT_ON_WRONG_HOST", f"id={ident} kind={kind}")
                continue
            if isinstance(clock, SameHostClockWitness) and clock.valid and (mono <= 0 or mono != wall or plan <= 0):
                clock.invalidate("SAME_HOST_CLOCK_EVENT_INVALID", f"id={ident}: positive shared MonoNS/WallNS and PlanNS required")
            numbers[kind] += 1
            first.setdefault(kind, row)
            if kind in (3, 4):
                self.receiver_first = mono if self.receiver_first is None else min(self.receiver_first, mono)
                self.receiver_last = mono if self.receiver_last is None else max(self.receiver_last, mono)
            identity_wrong |= session != expected_session
            if plan_reference is None:
                plan_reference = plan
            elif plan != plan_reference:
                plan_wrong = True
            wrong |= result == 6
            if kind in (1, 7) and result != 0:
                self.problem("NONFINAL_STAGE_RESULT_INVALID", f"id={ident} kind={kind}")
            if kind in (1, 3, 4) or (kind == 5 and result == 0):
                wrong |= size != 1024
            mapping = source_mapping if host == source else receiver_mapping
            for i, value in enumerate((connection, sequence)):
                if value:
                    if mapping[i] and mapping[i] != value:
                        mapping_wrong = True
                    mapping[i] = value
            if kind == 2:
                sync |= aux == 1
                if aux == 1 and result != 0:
                    numbers["ambiguous"] += 1
                elif result == 0:
                    source_accept = True
                    numbers["admission_ok"] += 1
                else:
                    source_reject = True
                    numbers["admission_reject"] += 1
            if kind == 5 and result != 0 and (errors is None or mono < errors[10]):
                errors = row
        if not valid_id:
            # Disconnect has no business ID; do not turn an intentional disconnect
            # with ID=0 in an empty warmup into a wrong response.
            if numbers or identity_wrong:
                self.full.counts["wrong_responses"] += 1
                self.problem("ID_OUTSIDE_PLAN", ident)
            return
        if not numbers and not identity_wrong:
            return
        identity_wrong |= plan_wrong
        wrong |= identity_wrong or mapping_wrong
        counts = _empty_counts()
        counts["identity_mismatches"] = int(identity_wrong)
        counts["local_mapping_mismatches"] = int(mapping_wrong)
        counts["admission_ok_events"] = numbers["admission_ok"]
        counts["admission_reject_events"] = numbers["admission_reject"]
        counts["completion_events"] = numbers[5]
        counts["completion_ids"] = int(numbers[5] > 0)
        counts["duplicate_responses"] = max(0, numbers[5] - 1)
        counts["duplicate_requests"] = max(0, numbers[3] - 1)
        counts["duplicate_events"] = sum(max(0, numbers[kind] - 1) for kind in (1, 2, 4, 7))
        counts["wrong_responses"] = int(wrong)
        counts["sync_admission_ambiguous"] = int(sync)
        counts["unclassified_sync_returns"] = int(numbers["ambiguous"] > 0)
        counts["explicit_unoffered"] = int(numbers[7] > 0)
        counts["offered"] = int(numbers[1] > 0)
        counts["direct_rejects"] = int(source_reject)
        # A conflicting reject remains a reject, never a successful accepted ID.
        counts["accepted"] = int(source_accept and not source_reject)
        if sync:
            self.problem("SYNC_ADMISSION_NOT_INDEPENDENT", ident)
        if numbers[2] != 1 and numbers[1]:
            self.problem("ADMISSION_EVENT_COUNT_INVALID", ident)
        if numbers[1] != 1 and any(numbers[k] for k in (2, 3, 4, 5)):
            self.problem("OFFER_EVENT_COUNT_INVALID", ident)
        if numbers[7] and numbers[1]:
            self.problem("OFFER_AND_UNOFFERED_CONFLICT", ident)
        if source_accept and source_reject:
            self.problem("CONFLICTING_ADMISSIONS", ident)
        if counts["duplicate_events"]:
            self.problem("DUPLICATE_RAW_STAGE_EVENTS", ident)
        if source_reject and numbers[5]:
            self.problem("RESULT_AFTER_DIRECT_REJECTION", ident)
        counts["accepted_without_handler"] = int(bool(counts["accepted"] and not numbers[3]))
        counts["reply_without_completion"] = int(bool(numbers[4] and not numbers[5]))
        offer = first.get(1)
        if offer is not None:
            planned_start = offer[12] - ident * self.denominator // self.rate
            if self.start is None:
                self.start = planned_start
            elif self.start != planned_start:
                self.problem("SOURCE_PLAN_NOT_CONSISTENT_WITH_ID_RATE", ident)
            self.last_offer = offer[10] if self.last_offer is None else max(self.last_offer, offer[10])
            if self.first_offer is None or offer[10] < self.first_offer:
                self.first_offer, self.first_offer_wall = offer[10], offer[11]
            self.arrival("offered", offer[10])
            self.add_sample(1, offer[10] - offer[12], expected_session, window)
        completion = first.get(5)
        if completion is not None and (self.last_result is None or completion[10] > self.last_result):
            self.last_result, self.last_result_wall = completion[10], completion[11]
        unique = (counts["accepted"] and numbers[1] == numbers[2] == numbers[3] == numbers[4] == numbers[5] == 1
                  and first[1][6] == first[3][6] == first[4][6] == first[5][6] == 0 and not wrong)
        if counts["accepted"]:
            if errors is not None:
                key = {2: "busy", 3: "timeouts", 4: "status_errors"}.get(errors[6], "other_final_errors")
                counts[key] = 1
            elif unique:
                counts["unique_success"] = 1
            elif not numbers[5]:
                counts["without_result"] = 1
            else:
                # An OK callback alone is not a uniquely reconciled success.
                counts["without_result"] = 1
                self.problem("SUCCESS_CHAIN_NOT_RECONCILED", ident)
        elif numbers[5] and not source_reject:
            counts["unclassified_results"] = 1
            self.problem("COMPLETION_WITHOUT_ACCEPTANCE", ident)
        if unique:
            self.arrival("unique_success", completion[10])
            self.add_sample(2, completion[10] - offer[10], expected_session, window)
            if clock.valid:
                try:
                    if isinstance(clock, SameHostClockWitness):
                        chain = [first[kind][10] for kind in (1, 3, 5)]
                        if chain != sorted(chain) or first[2][10] < chain[0] or first[4][10] < chain[1]:
                            raise EvidenceError("same-host event chain is not monotonic (API returns may follow callback)")
                    handler = first[3]
                    source_a = clock.to_a(source, offer[11])
                    handler_a = clock.to_a(1 - source, handler[11])
                    planned_a = clock.to_a(source, offer[11] + offer[12] - offer[10])
                    if handler_a < source_a or handler_a < planned_a:
                        raise EvidenceError("negative corrected one-way/schedule latency")
                    self.add_sample(3, handler_a - source_a, expected_session, window)
                    self.add_sample(4, handler_a - planned_a, expected_session, window)
                except EvidenceError as error:
                    clock.invalidate("CLOCK_EVENT_CONVERSION_INVALID", error)
        for bucket in self.buckets(expected_session, window):
            for key, value in counts.items():
                bucket.counts[key] += value

    def disconnect(self, row, clock):
        host = row[0]
        mono, wall, aux = row[10], row[11], row[13]
        if aux == 1:
            self.full.counts["intentional_disconnects"] += 1
            return
        if aux == -1:
            self.full.counts["internal_errors"] += 1
            return
        definite = False
        if host == self.direction and self.first_offer is not None:
            end = max(self.last_offer, self.last_result if self.last_result is not None else self.last_offer)
            definite = self.first_offer <= mono <= end
        elif host != self.direction and self.receiver_first is not None:
            definite = self.receiver_first <= mono < self.receiver_last
        if not definite and clock.valid and self.first_offer_wall is not None and self.last_result_wall is not None:
            try:
                observed = clock.to_a(host, wall)
                first = clock.to_a(self.direction, self.first_offer_wall)
                last = clock.to_a(self.direction, self.last_result_wall)
                # Avoid asserting temporal order within the external error bound.
                definite = first + 2 * clock.error < observed < last - 2 * clock.error
            except EvidenceError:
                # Shutdown may be after the clock's measured interval. It does
                # not invalidate the request latency clock or prove a failure.
                pass
        if definite:
            self.full.counts["unexpected_disconnects"] += 1
        else:
            self.full.counts["ambiguous_disconnects"] += 1
            self.problem("DISCONNECT_OUTSIDE_PROVEN_ACTIVE_INTERVAL", f"host={host} mono={mono}")

    def finalize(self):
        for bucket in [self.full, *self.sessions, *self.windows,
                       *(bucket for window in self.window_sessions for bucket in window)]:
            c = bucket.counts
            # This difference is missing/unoffered schedule evidence, NOT loss.
            c["unoffered"] = max(0, c["planned"] - c["offered"])
        c = self.full.counts
        if c["planned"] != c["offered"] + c["unoffered"] or c["offered"] != c["accepted"] + c["direct_rejects"]:
            self.problem("SCHEDULE_OR_ADMISSION_NOT_RECONCILED")
        terminal = sum(c[k] for k in ("unique_success", "busy", "timeouts", "status_errors", "other_final_errors", "without_result"))
        if terminal != c["accepted"]:
            self.problem("RESULTS_NOT_RECONCILED")
        if c["without_result"] or c["unoffered"]:
            self.problem("MISSING_EVENTS_OR_UNOFFERED_NOT_PROVED_LOSS")

    def output(self, clock, raw_verified, recorder_drops, assessor):
        clock_data = clock.output()
        output = self.full.output(clock.valid)
        duration_s = self.duration / SECOND
        rates = {name: self.full.counts[name] / duration_s if duration_s else None
                 for name in ("planned", "offered", "accepted", "unique_success")}
        rates["unique_success_during_phase"] = sum(x["unique_success"] for x in self.seconds) / duration_s if duration_s else None
        lag = output["latency_ns"]["injection_lag"]
        one_way = output["latency_ns"]["one_way"]
        slip = max(0, self.last_offer - (self.start + self.duration)) if self.last_offer is not None and self.start is not None else None
        metrics = {"counts": self.full.counts, "duration_seconds": duration_s,
                   "rate_per_second": self.rate / (self.denominator // SECOND),
                   "raw_evidence_verified": raw_verified, "recorder_drops": recorder_drops,
                   "environment_admitted": False, "generator_120k_qualified": False, "open_loop": False,
                   "offered_each_second": [x["offered"] for x in self.seconds],
                   "offered_after_measurement": self.offered_after,
                   "latency_unique_samples": one_way["count"] if one_way["available"] else None,
                   "injection_lag_p99_ns": lag["p99_ns"], "last_offer_slip_ns": slip,
                   "clock": clock_data, "one_way_p99_ns": one_way["p99_ns"]}
        assessment = assessor(metrics)
        # Extra reconciliation defects are not silently hidden by supplied-metric
        # arithmetic, and duplicate handler delivery is an explicit health failure.
        extra_health = [key for key in ("duplicate_requests", "internal_errors") if self.full.counts[key]]
        if extra_health:
            assessment = {"verdict": "REJECT_HEALTH", "reasons": [*extra_health, *assessment["reasons"]]}
        if assessment["verdict"] != "REJECT_HEALTH":
            assessment["reasons"] = sorted(set(assessment["reasons"]) | set(self.anomalies) | {"EXTERNAL_LAB_ADMISSION_PENDING"})
            assessment["verdict"] = "INCONCLUSIVE"
        output.update(phase="warmup" if self.phase == 1 else "measure", phase_code=self.phase,
                      direction="A->B" if self.direction == 0 else "B->A", direction_code=self.direction,
                      rates_per_second=rates, metrics=metrics, assessment=assessment,
                      admission_semantics="public API return, not internal admission timestamp; Aux=1 is provisional Sync classification",
                      anomalies=dict(sorted(self.anomalies.items())),
                      event_reconciliation_complete=not bool(self.anomalies),
                      source_phase_start_mono_ns=self.start,
                      last_offer_slip_ns=slip,
                      drain_ns=max(0, self.last_result - self.last_offer) if self.last_result is not None and self.last_offer is not None else None,
                      offered_after_phase=self.offered_after, unique_success_after_phase=self.completed_after,
                      per_second=self.seconds,
                      per_session=[{"session": s, **bucket.output(clock.valid, self.duration)} for s, bucket in enumerate(self.sessions)],
                      windows=[{"index": w, "start_offset_ns": w * WINDOW,
                                "end_offset_ns": min((w + 1) * WINDOW, self.duration),
                                **bucket.output(clock.valid, min(WINDOW, self.duration - w * WINDOW)),
                                "per_session": [{"session": s, **b.output(clock.valid, min(WINDOW, self.duration - w * WINDOW))}
                                                for s, b in enumerate(self.window_sessions[w])]}
                               for w, bucket in enumerate(self.windows)])
        return output


def _assessor():
    # Explicit trusted sibling path works with python -I; evidence directories
    # never join sys.path and cannot supply an imported json.py/r5_assess.py.
    spec = importlib.util.spec_from_file_location("neta_r5_supplied_arithmetic", Path(__file__).with_name("r5_assess.py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module.assess_run


def _base_result():
    return {"schema": 1, "verdict": "INCONCLUSIVE", "actual_R5_execution": "NOT_ESTABLISHED",
            "performance_gate": "DISABLED", "external_lab_admission": "PENDING",
            "evidence_scope": "reconciliation of supplied raw files only; no physical environment, generator capacity, clock provenance or R5 execution admission",
            "definite_network_loss_inferred_from_absence": False,
            "diagnostics": {"unattributed_wrong_payloads": 0, "phase": "UNKNOWN",
                            "health_verdict": "NO_OBSERVED_UNATTRIBUTED_FAILURE", "examples": []},
            "raw_acquisition": {"verified": False, "status": "INCONCLUSIVE",
                                "scope": "declared file hashes, lengths, format and recorder counters only; not acquisition provenance or physical qualification"},
            "streams": [], "issues": []}


def reconcile(a, b, *, clock=None, same_host_monotonic=False, chunk_records=DEFAULT_CHUNK_RECORDS, fan_in=32, temp_root=None):
    """Return JSON-ready evidence-only metrics; invalid evidence is INCONCLUSIVE.

    Programmer/CLI resource option errors raise ValueError. Input integrity and
    identity errors instead produce an INCONCLUSIVE report with bounded issues.
    """
    if not integer(chunk_records, 1) or chunk_records > MAX_CHUNK_RECORDS:
        raise ValueError(f"chunk_records must be 1..{MAX_CHUNK_RECORDS}")
    if not integer(fan_in, 2) or fan_in > MAX_FAN_IN:
        raise ValueError(f"fan_in must be 2..{MAX_FAN_IN}")
    result = _base_result()
    if same_host_monotonic:
        result.update(result_scope="R5-LOCAL_SINGLE_HOST_DIAGNOSTIC",
                      evidence_scope="supplied single-host Linux common-clock diagnostics only; no cross-host clock bound, hardware/PTP, generator qualification, environment or R5 admission")
    raw_issues, issues = Issues(), Issues()
    a, b = Path(a).resolve(), Path(b).resolve()
    witness = None
    try:
        if a == b:
            raise EvidenceError("A and B evidence directories must be distinct")
        ma, ia = _load_manifest(a, "client")
        mb, ib = _load_manifest(b, "server")
        config, directions = _configuration(ma, mb)
        result.update(run_id=ma["run_id"], implementation=ma["implementation"], config=config,
                      inputs={"a": ia, "b": ib})
        root = Path(temp_root or tempfile.gettempdir()).resolve()
        if any(root.is_relative_to(directory) for directory in (a, b)):
            raise EvidenceError("temporary root must be outside both evidence directories (set TMPDIR)")
        with tempfile.TemporaryDirectory(prefix="neta-r5-reconcile-", dir=root) as temporary:
            events = ExternalSort(temporary, "events", SORT_EVENT, chunk_records, fan_in, _event_key)
            samples = ExternalSort(temporary, "samples", SAMPLE, chunk_records, fan_in)
            ranges = [[None, None], [None, None]]
            disconnect_path = Path(temporary) / "disconnects.bin"
            with disconnect_path.open("xb") as disconnects:
                _acquire(a, ma, ia, 0, events, raw_issues, ranges, disconnects, result["diagnostics"])
                _acquire(b, mb, ib, 1, events, raw_issues, ranges, disconnects, result["diagnostics"])
            witness = (SameHostClockWitness(ma, mb, ranges, clock) if same_host_monotonic
                       else ClockWitness(clock, temporary, ranges))
            streams = {(phase, direction): Stream(phase, direction, config, directions, samples, issues)
                       for phase in (1, 2) for direction in directions}
            for key, grouped in itertools.groupby(events.rows(), key=lambda row: (row[3], row[4], row[1])):
                phase, direction, ident = key
                stream = streams.get((phase, direction))
                if stream is None:
                    for _ in grouped:
                        raw_issues.add("EVENT_DIRECTION_OUTSIDE_CONFIG", direction)
                else:
                    stream.reduce(ident, grouped, witness)
            with disconnect_path.open("rb") as disconnects:
                while True:
                    raw = disconnects.read(SORT_EVENT.size)
                    if not raw:
                        break
                    row = SORT_EVENT.unpack(raw)
                    stream = streams.get((row[3], row[4]))
                    if stream is not None:
                        stream.disconnect(row, witness)
            for stream in streams.values():
                stream.finalize()
            # Optional generator summaries are cross-checks, never physical or
            # 120k/s qualification. Receiver manifests normally have no summary.
            for host, manifest in enumerate((ma, mb)):
                summaries = manifest.get("generator", [])
                if summaries is None:
                    summaries = []
                if not isinstance(summaries, list):
                    raw_issues.add("GENERATOR_SUMMARY_INVALID", host)
                    continue
                seen = set()
                for summary in summaries:
                    if not isinstance(summary, dict) or type(summary.get("phase")) is not int or summary["phase"] not in (1, 2):
                        raw_issues.add("GENERATOR_SUMMARY_INVALID", host)
                        continue
                    phase = summary["phase"]
                    stream = streams.get((phase, host))
                    if stream is None or phase in seen:
                        raw_issues.add("GENERATOR_SUMMARY_INVALID", host)
                        continue
                    seen.add(phase)
                    for key in ("planned", "offered", "unoffered", "accepted", "direct_rejects"):
                        if key in ("accepted", "direct_rejects") and stream.full.counts["sync_admission_ambiguous"]:
                            continue
                        if key in summary and (not integer(summary[key]) or summary[key] != stream.full.counts[key]):
                            raw_issues.add("GENERATOR_RAW_COUNT_MISMATCH", f"host={host} phase={phase} {key}")
            for phase, direction, metric, value, session, window in samples.rows():
                for bucket in streams[(phase, direction)].buckets(session, window):
                    bucket.distributions[METRICS[metric]].consume(value)
            drops = ma["recorder"]["dropped"] + mb["recorder"]["dropped"]
            raw_verified = not raw_issues.counts
            result["raw_acquisition"].update(verified=raw_verified, status="VERIFIED_DECLARED_BYTES_AND_COUNTERS" if raw_verified else "INCONCLUSIVE")
            assessor = _assessor()
            result["streams"] = [stream.output(witness, raw_verified, drops, assessor) for _, stream in sorted(streams.items())]
            result["clock"] = witness.output()
            result["external_sort"] = {"chunk_records": chunk_records, "fan_in": fan_in,
                                       "events": events.stats, "samples": samples.stats,
                                       "temporary_files_outside_evidence": True,
                                       "quantile_method": "exact nearest rank over externally sorted integer nanoseconds"}
            health = [stream for stream in result["streams"] if stream["phase_code"] == 2 and stream["assessment"]["verdict"] == "REJECT_HEALTH"]
            # Corrupt/unverifiable raw bytes cannot establish a definite failure.
            # Missing clock/lab admission does not override an intact recorded rejection.
            if health and raw_verified:
                result["verdict"] = "REJECT_HEALTH"
            result["reasons"] = sorted({"EXTERNAL_LAB_ADMISSION_PENDING", *raw_issues.counts,
                                        *(reason for stream in result["streams"] if stream["phase_code"] == 2
                                          for reason in stream["assessment"]["reasons"])})
            witness.close()
            witness = None
    except (OSError, ValueError, UnicodeError, struct.error, RecursionError) as error:
        raw_issues.add("INVALID_OR_UNREADABLE_EVIDENCE", error)
    finally:
        if witness is not None:
            witness.close()
    result["issues"] = raw_issues.output() + issues.output()
    if raw_issues.counts:
        result["raw_acquisition"].update(verified=False, status="INCONCLUSIVE")
        result["verdict"] = "INCONCLUSIVE"
        result["reasons"] = sorted(set(result.get("reasons", [])) | set(raw_issues.counts) | {"EXTERNAL_LAB_ADMISSION_PENDING"})
    if result["diagnostics"]["unattributed_wrong_payloads"]:
        result["diagnostics"]["health_verdict"] = ("REJECT_HEALTH_UNATTRIBUTED" if result["raw_acquisition"]["verified"]
                                                     else "OBSERVED_UNVERIFIED_DIAGNOSTIC")
        result["reasons"] = sorted(set(result.get("reasons", [])) | {"UNATTRIBUTED_WRONG_PAYLOAD_OBSERVED"})
    return result


def _bounded_int(minimum, maximum):
    def parse(value):
        if not re.fullmatch(r"[0-9]+", value):
            raise argparse.ArgumentTypeError("must be a decimal integer")
        number = int(value)
        if not minimum <= number <= maximum:
            raise argparse.ArgumentTypeError(f"must be {minimum}..{maximum}")
        return number
    return parse


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--a", type=Path, required=True)
    parser.add_argument("--b", type=Path, required=True)
    parser.add_argument("--clock", type=Path)
    parser.add_argument("--same-host-monotonic", action="store_true", help="explicit single-host Linux common-clock diagnostics; incompatible with --clock")
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--chunk-records", type=_bounded_int(1, MAX_CHUNK_RECORDS), default=DEFAULT_CHUNK_RECORDS)
    parser.add_argument("--fan-in", type=_bounded_int(2, MAX_FAN_IN), default=32)
    args = parser.parse_args(argv)
    output = args.output.resolve()
    if not output.is_relative_to(ROOT / "artifacts") or output == ROOT / "artifacts":
        parser.error("output must be a new file under artifacts/")
    if any(output.is_relative_to(path.resolve()) for path in (args.a, args.b)):
        parser.error("output must be outside both evidence directories")
    if output.exists():
        parser.error("output already exists; refusing to overwrite")
    result = reconcile(args.a, args.b, clock=args.clock, same_host_monotonic=args.same_host_monotonic,
                       chunk_records=args.chunk_records, fan_in=args.fan_in)
    output.parent.mkdir(parents=True, exist_ok=True)
    try:
        with output.open("x", encoding="utf-8") as stream:
            json.dump(result, stream, indent=2, sort_keys=True, allow_nan=False)
            stream.write("\n")
    except OSError as error:
        parser.error(str(error))
    print(result["verdict"])
    return 0


if __name__ == "__main__":
    sys.exit(main())
