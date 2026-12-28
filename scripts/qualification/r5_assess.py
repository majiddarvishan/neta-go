#!/usr/bin/env python3
"""Apply D-078 arithmetic to supplied metrics; this does not collect/qualify evidence."""
import argparse
import hashlib
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
FAILURE_COUNTS = ("direct_rejects", "busy", "timeouts", "status_errors", "other_final_errors",
                  "definite_request_losses", "definite_response_losses", "wrong_responses",
                  "duplicate_responses", "unexpected_disconnects")
COUNTS = ("planned", "offered", "unoffered", "accepted", "direct_rejects", "unique_success",
          "busy", "timeouts", "status_errors", "other_final_errors", "without_result")


def integer(value):
    return isinstance(value, int) and not isinstance(value, bool) and value >= 0


def nearest_rank(values, numerator, denominator):
    if not values or not integer(numerator) or not integer(denominator) or not 0 < numerator <= denominator:
        raise ValueError("nonempty samples and a quantile in (0,1] are required")
    if any(not integer(value) for value in values):
        raise ValueError("latency samples must be nonnegative integer nanoseconds")
    rank = (len(values) * numerator + denominator - 1) // denominator
    return sorted(values)[rank - 1]


def assess_run(metrics):
    counts = metrics.get("counts", {})
    if any(value is not None and not integer(value) for value in counts.values()):
        raise ValueError("counts must be nonnegative integers or missing")
    failures = [key for key in FAILURE_COUNTS if integer(counts.get(key)) and counts[key] > 0]
    # A recorded definite failure stays a rejection even if clock evidence or
    # other fields are missing; missing records alone never become a loss count.
    if failures:
        return {"verdict": "REJECT_HEALTH", "reasons": failures}
    reasons = []
    if any(not integer(counts.get(key)) for key in COUNTS + FAILURE_COUNTS):
        reasons.append("INCOMPLETE_COUNTS")
    else:
        if counts["planned"] != counts["offered"] + counts["unoffered"]:
            reasons.append("SCHEDULE_NOT_RECONCILED")
        if counts["offered"] != counts["direct_rejects"] + counts["accepted"]:
            reasons.append("ADMISSION_NOT_RECONCILED")
        terminal = sum(counts[key] for key in ("unique_success", "busy", "timeouts", "status_errors", "other_final_errors", "without_result"))
        if counts["accepted"] != terminal:
            reasons.append("RESULTS_NOT_RECONCILED")
        if counts["without_result"] or counts["unoffered"]:
            reasons.append("MISSING_RESULT_OR_OFFER_NOT_PROVED_LOSS")
    duration = metrics.get("duration_seconds")
    rate = metrics.get("rate_per_second")
    if duration not in (300, 7200) or rate != 100000:
        reasons.append("NON_REFERENCE_LOAD")
    elif integer(counts.get("planned")) and counts["planned"] != duration * rate:
        reasons.append("WRONG_PLANNED_TOTAL")
    if metrics.get("environment_admitted") is not True:
        reasons.append("ENVIRONMENT_NOT_ADMITTED")
    if metrics.get("raw_evidence_verified") is not True or not integer(metrics.get("recorder_drops")) or metrics.get("recorder_drops") != 0:
        reasons.append("RAW_EVIDENCE_OR_RECORDER_NOT_QUALIFIED")
    if metrics.get("generator_120k_qualified") is not True or metrics.get("open_loop") is not True:
        reasons.append("GENERATOR_NOT_QUALIFIED")
    windows = metrics.get("offered_each_second")
    if duration not in (300, 7200) or not isinstance(windows, list) or len(windows) != duration:
        reasons.append("INCOMPLETE_PER_SECOND_RATE")
    elif any(not integer(n) or not 99000 <= n <= 101000 for n in windows):
        reasons.append("GENERATOR_SECOND_OUTSIDE_ONE_PERCENT")
    tail = metrics.get("offered_after_measurement")
    if not integer(tail):
        reasons.append("END_SLIP_OFFER_COUNT_MISSING")
    elif isinstance(windows, list) and all(integer(n) for n in windows) and integer(counts.get("offered")):
        if sum(windows) + tail != counts["offered"]:
            reasons.append("PER_SECOND_OFFERS_NOT_RECONCILED")
    samples = metrics.get("latency_unique_samples")
    if not integer(samples) or samples != counts.get("unique_success"):
        reasons.append("LATENCY_SAMPLE_COVERAGE_NOT_RECONCILED")
    lag = metrics.get("injection_lag_p99_ns")
    slip = metrics.get("last_offer_slip_ns")
    if not integer(lag) or lag > 100000 or not integer(slip) or slip > 1000000:
        reasons.append("GENERATOR_LAG_OR_END_SLIP_INVALID")
    clock = metrics.get("clock", {})
    error = clock.get("residual_error_bound_ns")
    gap = clock.get("max_sample_gap_ns")
    if (clock.get("verified") is not True or clock.get("before_and_after") is not True or
            not integer(error) or error > 50000 or not integer(gap) or gap > 1000000000):
        reasons.append("CLOCK_BOUND_OR_COVERAGE_INVALID")
    p99 = metrics.get("one_way_p99_ns")
    if not integer(p99):
        reasons.append("P99_MISSING_OR_INVALID")
    if reasons:
        return {"verdict": "INCONCLUSIVE", "reasons": reasons}
    if p99 + error <= 2000000:
        return {"verdict": "ACCEPT_SUPPLIED_METRICS", "reasons": [],
                "p99_interval_ns": [p99 - error, p99 + error]}
    if p99 - error > 2000000:
        return {"verdict": "REJECT_LATENCY", "reasons": ["P99_LOWER_BOUND_EXCEEDS_TWO_MS"],
                "p99_interval_ns": [p99 - error, p99 + error]}
    return {"verdict": "INCONCLUSIVE", "reasons": ["P99_ERROR_INTERVAL_CROSSES_TWO_MS"],
            "p99_interval_ns": [p99 - error, p99 + error]}


def assess_suite(plan, outcomes):
    expected = {run["run_id"]: run for run in plan["short_runs"]}
    if len(expected) != 75 or any(key not in expected for key in outcomes):
        raise ValueError("suite outcomes must name only the 75 planned run IDs")
    cases = {}
    for run_id, run in expected.items():
        key = f'{run["version"]}/{run["mode"]}/s{run["sessions"]}'
        result = outcomes.get(run_id, {"verdict": "NOT_RUN"})
        cases.setdefault(key, []).append(result["verdict"])
    results = {}
    for key, verdicts in cases.items():
        if len(verdicts) != 5:
            raise ValueError("every version/mode/session case must have five repetitions")
        if any(value.startswith("REJECT_") for value in verdicts):
            result = "REJECT"
        elif all(value == "ACCEPT_SUPPLIED_METRICS" for value in verdicts):
            result = "ACCEPT_SUPPLIED_METRICS"
        else:
            result = "INCONCLUSIVE"
        results[key] = {"verdict": result, "repetitions": verdicts}
    return {"cases": results, "durability": "NOT_ASSESSED_BY_SHORT_SUITE",
            "publication": "REQUIRES_SEPARATE_OWNER_DECISION",
            "evidence_scope": "arithmetic over supplied metrics; raw acquisition and verification are external"}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--input", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    output = args.output.resolve()
    if not output.is_relative_to(ROOT / "artifacts") or output == ROOT / "artifacts":
        parser.error("output must be a new file under artifacts/")
    output.parent.mkdir(parents=True, exist_ok=True)
    input_bytes = args.input.read_bytes()
    result = assess_run(json.loads(input_bytes))
    result["input_sha256"] = hashlib.sha256(input_bytes).hexdigest()
    result.update(evidence_scope="supplied metrics only; this tool does not verify physical hosts, raw events or clock witnesses",
                  actual_R5_execution="NOT_ESTABLISHED_BY_THIS_TOOL", performance_gate="DISABLED")
    with output.open("x") as stream:
        stream.write(json.dumps(result, indent=2, sort_keys=True) + "\n")
    print(result["verdict"])


if __name__ == "__main__":
    main()
