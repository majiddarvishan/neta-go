#!/usr/bin/env python3
"""Run explicitly labelled current-host probes or preflight the full R5 matrix."""
import argparse
from array import array
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import selectors
import shutil
import struct
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
EVENT = struct.Struct("<QIBBBBQIIqqqq")
SECOND = 1_000_000_000
HEALTH_FAILURE_COUNTS = (
    "direct_rejects", "busy", "timeouts", "status_errors", "other_final_errors",
    "definite_request_losses", "definite_response_losses", "wrong_responses",
    "duplicate_responses", "unexpected_disconnects", "duplicate_requests", "internal_errors",
)


def digest(path):
    h = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1 << 20), b""):
            h.update(block)
    return {"bytes": path.stat().st_size, "sha256": h.hexdigest()}


def budget(free_data, free_scratch):
    # Five fixed 64-byte stages per successful Async request, both processes.
    raw = (75 * 360 + 2 * 360 + 7260) * 100000 * 320
    scratch = 7200 * 100000 * 320 * 3
    reserve = 10 << 30
    return {"data_available_bytes": free_data, "scratch_available_bytes": free_scratch,
            "complete_matrix_raw_bytes": raw, "durability_scratch_budget_bytes": scratch,
            "reserve_bytes_each_filesystem": reserve,
            "full_matrix_fits": free_data >= raw + reserve and free_scratch >= scratch + reserve,
            "scope": "conservative raw and external-sort budget, not compression assumptions"}


def offer_metrics(directory):
    manifest = json.loads((directory / "manifest.json").read_text())
    phases = manifest.get("generator") or []
    phase = next(p for p in phases if p["phase"] == 2)
    duration = manifest["config"]["duration_ns"]
    rate = manifest["config"]["rate_per_second"]
    bins = array("Q", [0]) * 100001  # 100 ns bins through 10 ms; bounded tail.
    width = 100
    maximum = tail = seen = early = after = records = offer_rows = 0
    seconds = [0] * ((duration + SECOND - 1) // SECOND)
    start = phase["start_ns"]
    with (directory / "events.bin").open("rb") as stream:
        if stream.read(16) != struct.pack("<8sII", b"NETAR5EV", 1, 64):
            raise ValueError("bad event header")
        while block := stream.read(64 * 4096):
            if len(block) % 64:
                raise ValueError("truncated event record")
            records += len(block) // 64
            for row in struct.iter_unpack(EVENT.format, block):
                if row[2] != 2 or row[4] != 1:
                    continue
                offer_rows += 1
                mono, plan = row[9], row[11]
                lag = mono - plan
                if lag < 0:
                    early += 1
                    continue
                seen += 1
                maximum = max(maximum, lag)
                index = (lag + width - 1) // width
                if index < len(bins):
                    bins[index] += 1
                else:
                    tail += 1
                offset = mono - start
                if offset < 0:
                    early += 1
                elif offset >= duration:
                    after += 1
                else:
                    seconds[offset // SECOND] += 1
    p99 = None
    rank = (seen * 99 + 99) // 100
    cumulative = 0
    for index, count in enumerate(bins):
        cumulative += count
        if rank and cumulative >= rank:
            p99 = index * width
            break
    recorder = manifest["recorder"]
    full_seconds = duration % SECOND == 0
    valid = (not manifest["error"] and not early and phase["planned"] == seen
             and phase["unoffered"] == 0
             and recorder["dropped"] == recorder["write_errors"] == 0
             and p99 is not None and p99 <= 100000 and phase["last_offer_slip_ns"] <= 1000000
             and full_seconds and all(rate * 99 <= n * 100 <= rate * 101 for n in seconds)
             and sum(seconds) + after == seen)
    capture_issues = {
        "RUN_ERROR": bool(manifest["error"]),
        "RECORDER_DROPS": recorder["dropped"] != 0,
        "RECORDER_WRITE_ERRORS": recorder["write_errors"] != 0,
        "RECORDER_ACCOUNTING_MISMATCH": recorder["attempted"] != recorder["recorded"] + recorder["dropped"],
        "RAW_RECORD_COUNT_MISMATCH": records != recorder["recorded"],
        "SOURCE_OFFER_COUNT_MISMATCH": phase.get("offered") != offer_rows,
        "SOURCE_SCHEDULE_NOT_RECONCILED": phase["planned"] != offer_rows + phase["unoffered"],
        "INVALID_OFFER_TIMES": early != 0,
    }
    pacing_issues = {
        "EARLY_OR_INVALID_OFFERS": early != 0,
        "MISSING_PLANNED_OFFERS": phase["planned"] != seen or phase["unoffered"] != 0,
        "P99_UNAVAILABLE": p99 is None,
        "P99_EXCEEDS_100US": p99 is not None and p99 > 100000,
        "END_SLIP_EXCEEDS_1MS": phase["last_offer_slip_ns"] > 1000000,
        "NON_WHOLE_SECOND_DURATION": not full_seconds,
        "SECOND_RATE_OUTSIDE_ONE_PERCENT": any(not rate * 99 <= n * 100 <= rate * 101 for n in seconds),
        "SECOND_COUNTS_NOT_RECONCILED": sum(seconds) + after != seen,
    }
    return {"offered": seen, "planned": phase["planned"], "unique_success": phase["unique_success"],
            "all_success":phase["planned"]==phase["unique_success"] and phase["pending"]==phase["direct_rejects"]==0,
            "direct_rejects":phase["direct_rejects"], "pending":phase["pending"],
            "duplicate_callbacks": phase.get("duplicate_callbacks"),
            "lag_p99_upper_ns": p99, "lag_max_ns": maximum, "lag_histogram_width_ns": width,
            "lag_above_10ms": tail, "early_or_invalid": early, "offered_each_second": seconds,
            "offered_after_measurement": after, "last_offer_slip_ns": phase["last_offer_slip_ns"],
            "recorder": recorder, "local_generator_gate": "PASS_OBSERVED_LOCAL_RUN" if valid else "NOT_QUALIFIED",
            "source_capture_checks": {"reasons": [key for key, failed in capture_issues.items() if failed],
                                      "scope": "source record and offer accounting, not full ID/payload verification"},
            "r5_pacing_checks": {"reasons": [key for key, failed in pacing_issues.items() if failed],
                                 "p99_max_ns": 100000, "end_slip_max_ns": 1000000,
                                 "rate_deviation_max": 0.01},
            "qualification_scope": "this local duration/configuration only, not dedicated two-host admission"}


def local_assessment(generator, reconciliation=None, *, dry=False):
    capture_reasons = list(generator["source_capture_checks"]["reasons"])
    pacing_reasons = generator["r5_pacing_checks"]["reasons"]
    counts = {key: generator[key] for key in ("offered", "unique_success", "direct_rejects", "pending")}
    unsuccessful = generator["offered"] - generator["unique_success"] - generator["direct_rejects"] - generator["pending"]
    counts["unsuccessful_source_results"] = max(0, unsuccessful)
    health_reasons = []
    if generator["direct_rejects"]:
        health_reasons.append("SOURCE_DIRECT_REJECTS")
    if unsuccessful > 0:
        health_reasons.append("UNSUCCESSFUL_SOURCE_RESULTS")
    health_gaps = []
    if unsuccessful < 0:
        health_gaps.append("SOURCE_RESULT_ACCOUNTING_MISMATCH")
    if generator["pending"]:
        health_gaps.append("SOURCE_RESULTS_PENDING")
    if generator["planned"] != generator["offered"]:
        health_gaps.append("SOURCE_OFFERS_INCOMPLETE")
    duplicates = generator["duplicate_callbacks"]
    counts["duplicate_callbacks"] = duplicates
    if not isinstance(duplicates, int) or isinstance(duplicates, bool) or duplicates < 0:
        health_gaps.append("SOURCE_DUPLICATE_COUNT_MISSING_OR_INVALID")
    elif duplicates:
        health_reasons.append("SOURCE_DUPLICATE_CALLBACKS")
    if not dry:
        reconciliation = reconciliation or {}
        streams = reconciliation.get("streams", [])
        measurement = [s for s in streams if s.get("phase_code") == 2]
        if reconciliation.get("raw_acquisition", {}).get("verified") is not True:
            capture_reasons.append("RAW_VERIFICATION_NOT_ESTABLISHED")
        if not streams or any(s.get("event_reconciliation_complete") is not True for s in streams):
            capture_reasons.append("EVENT_RECONCILIATION_INCOMPLETE")
        if not measurement:
            capture_reasons.append("MEASUREMENT_STREAM_MISSING")
        for key in (*HEALTH_FAILURE_COUNTS, "unoffered", "without_result"):
            values = [s.get("counts", {}).get(key) for s in measurement]
            known = [v for v in values if isinstance(v, int) and not isinstance(v, bool) and v >= 0]
            counts[key] = sum(known) if values and len(known) == len(values) else None
            if len(known) != len(values) or not values:
                health_gaps.append("INCOMPLETE_HEALTH_COUNT:" + key)
            if key in HEALTH_FAILURE_COUNTS and any(known):
                health_reasons.append(key)
            elif key in ("unoffered", "without_result") and any(known):
                health_gaps.append(key)
    capture_reasons = sorted(set(capture_reasons))
    if capture_reasons:
        health_gaps.append("CAPTURE_EVIDENCE_INCOMPLETE")
    health = ("FAILURES_OBSERVED" if health_reasons else
              "INCOMPLETE_EVIDENCE" if health_gaps else "NO_FAILURES_OBSERVED")
    pacing = ("INCOMPLETE_EVIDENCE" if capture_reasons else
              "DOES_NOT_CONFORM" if pacing_reasons else "CONFORMS_LOCAL_CHECKS")
    return {"schema": 1,
            "capture": {"verdict": "INCOMPLETE_EVIDENCE" if capture_reasons else "CHECKS_PASSED",
                        "reasons": capture_reasons,
                        "scope": generator["source_capture_checks"]["scope"] if dry else
                                 "source accounting plus reconciler raw and event checks"},
            "pacing": {"verdict": pacing, "reasons": list(pacing_reasons),
                       "scope": "local numeric D-078 pacing checks only, not full R5 or independent-generator qualification"},
            "health": {"verdict": health, "reasons": sorted(set(health_reasons + health_gaps)), "counts": counts,
                       "scope": "dry source summary only, no TCP" if dry else "observed measurement streams and source summary, not SLA"},
            "r5_qualification": "NOT_ESTABLISHED", "performance_gate": "DISABLED"}


def read_json_until(process, key, timeout=15):
    deadline = time.monotonic() + timeout
    while True:
        with selectors.DefaultSelector() as selector:
            selector.register(process.stdout, selectors.EVENT_READ)
            if not selector.select(max(0, deadline - time.monotonic())):
                raise TimeoutError("process did not announce " + key)
            line = process.stdout.readline()
        if not line:
            raise RuntimeError("process exited before " + key)
        row = json.loads(line)
        if row.get(key):
            return row


def stop_own(process):
    if process.poll() is None:
        process.terminate()
    try:
        return process.communicate(timeout=40)
    except subprocess.TimeoutExpired:
        process.kill()
        return process.communicate(timeout=5)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mode", choices=("preflight", "qualify", "probe"), required=True)
    parser.add_argument("--binary", type=Path)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--seconds", type=int, default=5)
    parser.add_argument("--repetitions", type=int, default=3)
    parser.add_argument("--gomaxprocs", type=int, default=6)
    args = parser.parse_args()
    if not 1 <= args.seconds <= 300 or not 1 <= args.repetitions <= 5 or not 1 <= args.gomaxprocs <= 12:
        parser.error("seconds 1..300, repetitions 1..5, gomaxprocs 1..12 required")
    out = args.output.resolve()
    if out.parent != ROOT / "artifacts":
        parser.error("output must be a fresh immediate child of artifacts/")
    out.mkdir(exist_ok=False)
    env = dict(os.environ, GOMAXPROCS=str(args.gomaxprocs))
    data_free = shutil.disk_usage(ROOT / "artifacts").free
    scratch_free = shutil.disk_usage(tempfile.gettempdir()).free
    record = {"schema": 1, "scope": "R5_LOCAL_SINGLE_HOST_NOT_10G_QUALIFICATION", "mode": args.mode,
              "created_utc": dt.datetime.now(dt.timezone.utc).isoformat(),
              "head": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT).decode().strip(),
              "storage_preflight": budget(data_free, scratch_free), "gomaxprocs_each_process": args.gomaxprocs,
              "two_host_10g": "BACKLOG", "performance_gate": "DISABLED", "runs": []}
    if args.mode == "preflight":
        record["status"] = "CAPACITY_AVAILABLE_NOT_RUN" if record["storage_preflight"]["full_matrix_fits"] else "FULL_MATRIX_BLOCKED_STORAGE"
        (out / "result.json").write_text(json.dumps(record, indent=2) + "\n")
        print(json.dumps(record, indent=2))
        return
    if args.binary is None or not args.binary.is_file():
        parser.error("an existing built --binary is required")
    binary = args.binary.resolve()
    record["binary"] = digest(binary)
    count_runs = args.repetitions if args.mode == "qualify" else 15
    estimated = count_runs * (args.seconds + (1 if args.mode == "probe" else 0)) * (120000 if args.mode == "qualify" else 100000) * 320
    if data_free < estimated + (10 << 30) or scratch_free < args.seconds * 100000 * 320 * 3 + (10 << 30):
        raise RuntimeError("insufficient space for this explicit probe and scratch budget")
    try:
        cases = [("dry", "candidate", "T", 10)] * args.repetitions if args.mode == "qualify" else [
            ("tcp", implementation, mode, sessions) for sessions in (1, 10, 100)
            for implementation, mode in (("reference", "P"), ("candidate", "P"), ("reference", "M"), ("candidate", "M"), ("candidate", "T"))]
        for index, (kind, implementation, mode, sessions) in enumerate(cases):
            run_id = f"{out.name}-{index:02d}-{implementation}-{mode}-s{sessions}"
            source = ROOT / "artifacts" / (run_id + "-A")
            receiver = ROOT / "artifacts" / (run_id + "-B")
            common = [str(binary), "--scope=single-host", "--run-id=" + run_id,
                      "--implementation=" + implementation, "--mode=" + mode, "--sessions=" + str(sessions),
                      "--rate=" + ("120000" if kind == "dry" else "100000"),
                      "--duration=" + str(args.seconds) + "s", "--drain=35s", "--spin-window=100us"]
            result = {"run_id": run_id, "implementation": implementation, "mode": mode, "sessions": sessions,
                      "seconds": args.seconds, "scope": "LOCAL_INSTRUMENT_PROBE" if kind == "dry" else "LOCAL_REDUCED_DURATION_PROBE_NOT_D078_MATRIX",
                      "A": str(source.relative_to(ROOT))}
            if kind == "dry":
                command = common + ["--role=dry", "--output=" + str(source)]
                with (out / f"run-{index}.log").open("xb") as log:
                    process = subprocess.run(command, cwd=ROOT, env=env, stdout=log, stderr=subprocess.STDOUT, timeout=args.seconds + 60)
                result["command"] = command
                result["exit"] = process.returncode
                result["generator"] = offer_metrics(source)
            else:
                common += ["--warmup=1s"]
                with (out / f"server-{index}.log").open("xb") as server_errors:
                    server = subprocess.Popen(common + ["--role=server", "--address=127.0.0.1:0", "--output=" + str(receiver)], cwd=ROOT, env=env, stdout=subprocess.PIPE, stderr=server_errors, bufsize=0)
                    try:
                        ready = read_json_until(server, "listening")
                        command = common + ["--role=client", "--address=" + ready["address"], "--output=" + str(source)]
                        with (out / f"client-{index}.log").open("xb") as log:
                            client = subprocess.run(command, cwd=ROOT, env=env, stdout=log, stderr=subprocess.STDOUT, timeout=args.seconds + 60)
                        stop_own(server)
                        result.update(command=command, exit=client.returncode, server_exit=server.returncode, B=str(receiver.relative_to(ROOT)))
                    finally:
                        if server.poll() is None:
                            stop_own(server)
                result["generator"] = offer_metrics(source)
                analyzed = out / f"reconcile-{index}.json"
                command = ["python3", "-I", "-B", "scripts/qualification/r5_reconcile.py", "--a", str(source), "--b", str(receiver), "--output", str(analyzed), "--same-host-monotonic"]
                with (out / f"reconcile-{index}.log").open("xb") as log:
                    analysis = subprocess.run(command, cwd=ROOT, env=env, stdout=log, stderr=subprocess.STDOUT, timeout=600)
                if analysis.returncode:
                    raise RuntimeError("reconciliation failed; raw traces retained")
                metrics = json.loads(analyzed.read_text())
                result.update(reconciliation=analyzed.name, reconciliation_digest=digest(analyzed), verdict=metrics["verdict"], raw_verified=metrics["raw_acquisition"]["verified"],
                              streams=[{"phase": s["phase_code"], "direction": s["direction_code"], "counts": s["counts"], "latency_ns": s["latency_ns"]} for s in metrics["streams"]])
            result["local_assessment"] = local_assessment(result["generator"], metrics if kind == "tcp" else None, dry=kind == "dry")
            result["source_manifest"] = digest(source / "manifest.json")
            record["runs"].append(result)
            (out / "progress.json").write_text(json.dumps(record, indent=2) + "\n")
            print(json.dumps({"completed": index + 1, "total": len(cases), "run_id": run_id, "exit": result["exit"],
                              "generator": result["generator"]["local_generator_gate"],
                              **{axis: result["local_assessment"][axis]["verdict"] for axis in ("capture", "pacing", "health")}}), flush=True)
        record["status"] = "LOCAL_RUNS_RECORDED_NOT_10G_QUALIFICATION"
    except BaseException as error:
        record["status"], record["error"] = "FAILED_OR_INTERRUPTED", str(error)
        raise
    finally:
        record["finished_utc"] = dt.datetime.now(dt.timezone.utc).isoformat()
        (out / "result.json").write_text(json.dumps(record, indent=2) + "\n")


if __name__ == "__main__":
    main()
