#!/usr/bin/env python3
"""Prepare D-078's run ledger and capture local admission facts; never run load."""
import argparse
import datetime as dt
import hashlib
import json
from pathlib import Path
import platform
import random
import shutil
import subprocess

ROOT = Path(__file__).resolve().parents[2]
REFERENCE = "4ac9974e6a55fb84804657ee181d6f4ab324aa2f"
RATE = 100_000
PAYLOAD = 1024


def run_plan(seed):
    rng = random.Random(seed)
    runs = []
    for repetition in range(1, 6):
        sessions_order = rng.sample([1, 10, 100], 3)
        for group, sessions in enumerate(sessions_order):
            for mode_index, mode in enumerate(("P", "M", "T")):
                versions = ["reference", "candidate"] if mode != "T" else ["candidate"]
                if mode != "T" and (repetition + group + mode_index) % 2:
                    versions.reverse()
                for version in versions:
                    runs.append({
                        "run_id": f"r5-{seed}-{len(runs)+1:03d}-{version}-{mode}-s{sessions}-r{repetition}",
                        "version": version, "mode": mode, "sessions": sessions,
                        "repetition": repetition, "status": "NOT_RUN",
                        "warmup_seconds": 60, "measure_seconds": 300,
                        "rate_per_second": RATE, "payload_bytes": PAYLOAD,
                        "planned_requests": RATE * 300, "drain_limit_seconds": 35,
                        "request_timeout_seconds": 30, "protocol": "V2",
                        "bind_type": "bidirectional", "reconnect": False,
                        "busy_agreement": "explicit_each_peer",
                        "gomaxprocs_each_host": 8,
                        "max_response_payload_bytes": PAYLOAD if mode == "T" else None,
                        "candidate_response_reservation_bytes": PAYLOAD + 10 if mode == "T" else (1 << 20) if version == "candidate" else None,
                        "capacity_profile": "version_defaults" if mode == "P" else "D078_M",
                    })
    assert len(runs) == 75
    return {
        "schema": 1, "protocol_decision": "D-078", "seed": seed,
        "reference_sha": REFERENCE, "short_runs": runs,
        "matched_profile": {
            "pending_per_session": 512, "server_pending": 32768,
            "queue_frames_each_direction_per_session": 256,
            "queue_bytes_each_direction_per_session": 4 << 20,
            "application_concurrency_per_session": 1,
            "completion_concurrency_per_session": 1,
            "request_timeout_seconds": 30,
            "unmatched_resources": "retain approved candidate defaults; record reference absence",
        },
        "schedule": {"model": "open_loop", "offset_ns": "k * 10000", "session": "k mod N",
                     "retries": False, "last_offer_slip_limit_ns": 1_000_000},
        "generator_gate": {"dry_recorder_events_per_second": 120000,
                           "each_second_rate_deviation_max": 0.01,
                           "injection_lag_p99_max_ns": 100000},
        "timing_gate": {"one_way_p99_max_ns": 2000000,
                        "residual_error_bound_max_ns": 50000,
                        "clock_sample_interval_max_seconds": 1,
                        "method": "hardware PTP or independently documented bounded equivalent",
                        "quantile": "nearest rank ceil(q*N), all valid unique samples"},
        "health_gate": {"rejects": 0, "busy": 0, "timeouts": 0, "definite_losses": 0,
                        "wrong_or_duplicate_response": 0, "unexpected_disconnect": 0},
        "durability": {"run_id": f"r5-{seed}-durability-T-s100", "version": "candidate",
                       "mode": "T", "sessions": 100, "measure_seconds": 7200,
                       "warmup_seconds": 60, "rate_per_second": RATE,
                       "payload_bytes": PAYLOAD, "max_response_payload_bytes": PAYLOAD,
                       "planned_requests": 720_000_000, "window_seconds": 300,
                       "windows": 24, "drain_limit_seconds": 35,
                       "idle_before_warmup_seconds": 600, "idle_after_drain_seconds": 600,
                       "stop_and_wait_callbacks": "record independently after post-load idle",
                       "requires": "all short-run qualification and instrument admission",
                       "status": "NOT_RUN"},
        "supplementary": [
            {"id": "mixed-sync-async", "run_id": f"r5-{seed}-mixed-sync-async-T-s10",
             "version": "candidate", "mode": "T", "workload": "mixed",
             "sessions": 10, "measure_seconds": 300, "warmup_seconds": 60,
             "drain_limit_seconds": 35, "sync_fraction": 0.5, "async_fraction": 0.5,
             "independent_sync_callers": True, "rate_per_second": RATE, "status": "NOT_RUN"},
            {"id": "bidirectional", "run_id": f"r5-{seed}-bidirectional-T-s10",
             "version": "candidate", "mode": "T", "workload": "bidirectional",
             "sessions": 10, "measure_seconds": 300, "warmup_seconds": 60,
             "drain_limit_seconds": 35, "rate_per_second": RATE,
             "request_rate_each_direction": 50000, "status": "NOT_RUN"},
        ],
        "storage": {"illustrative_bytes_per_request_per_host": 64,
                    "short_measure_bytes_per_host": 75 * 30_000_000 * 64,
                    "durability_measure_bytes_per_host": 720_000_000 * 64,
                    "actual_recorder_format_and_free_space": "NOT_QUALIFIED"},
        "status": "PLANNED_NOT_EXECUTED", "ready_to_run": False,
        "requires": ["two admitted physical hosts and dedicated 10Gb/s path",
                     "qualified recorder/generator and complete bounded clock evidence",
                     "exact candidate/reference binaries and effective configurations"],
    }


def read_text(path):
    try:
        return Path(path).read_text().strip()
    except (OSError, UnicodeError):
        return None


def local_environment():
    cpu_text = read_text("/proc/cpuinfo") or ""
    cores, model = set(), None
    for block in cpu_text.split("\n\n"):
        fields = dict(line.split(":", 1) for line in block.splitlines() if ":" in line)
        fields = {k.strip(): v.strip() for k, v in fields.items()}
        if "physical id" in fields and "core id" in fields:
            cores.add((fields["physical id"], fields["core id"]))
        model = model or fields.get("model name")
    meminfo = read_text("/proc/meminfo") or ""
    total = next((int(line.split()[1]) * 1024 for line in meminfo.splitlines() if line.startswith("MemTotal:")), None)
    interfaces = []
    for interface in sorted(Path("/sys/class/net").glob("*")):
        # A veth/bridge reporting 10000 is not a physical 10Gb/s path witness.
        if not (interface / "device").exists():
            continue
        speed = read_text(interface / "speed")
        interfaces.append({"name": interface.name, "operstate": read_text(interface / "operstate"),
                           "mtu": read_text(interface / "mtu"),
                           "speed_mbps": int(speed) if speed and speed.lstrip("-").isdigit() and int(speed) > 0 else None})
    return {"label": "local-workspace-host", "hostname": platform.node(),
            "kernel": platform.release(), "platform": platform.system(),
            "cpu_model": model, "physical_cores_observed": len(cores) or None,
            "memtotal_bytes_observed": total,
            "isolated_cpus": read_text("/sys/devices/system/cpu/isolated"),
            "physical_interfaces": interfaces,
            "clock_tools_present": {name: shutil.which(name) is not None for name in ("ptp4l", "pmc", "chronyc")},
            "clock_residual_error_bound_ns": None,
            "peer_host": None, "dedicated_cpu_allocation_verified": False,
            "dedicated_path_verified": False, "clock_verified": False}


def admission(facts):
    failures = []
    if facts.get("peer_host") is None:
        failures.append("SECOND_PHYSICAL_HOST_NOT_CONFIGURED")
    cores = facts.get("physical_cores_observed")
    if cores is None or cores < 8:
        failures.append("LOCAL_PHYSICAL_CORE_REQUIREMENT_NOT_MET_OR_UNKNOWN")
    memory = facts.get("memtotal_bytes_observed")
    if memory is None or memory < (32 << 30):
        failures.append("LOCAL_OS_MEMORY_BUDGET_BELOW_32_GIB_OR_UNKNOWN")
    if not any(n.get("operstate") == "up" and n.get("speed_mbps") == 10000 and str(n.get("mtu")) == "1500" for n in facts.get("physical_interfaces", [])):
        failures.append("NO_ACTIVE_PHYSICAL_10GB_MTU1500_WITNESS")
    if not facts.get("dedicated_cpu_allocation_verified"):
        failures.append("DEDICATED_CORES_NOT_VERIFIED")
    if not facts.get("dedicated_path_verified"):
        failures.append("DEDICATED_TWO_HOST_PATH_NOT_VERIFIED")
    error_bound = facts.get("clock_residual_error_bound_ns")
    if not facts.get("clock_verified") or error_bound is None or error_bound > 50000 or error_bound < 0:
        failures.append("CLOCK_ERROR_BOUND_NOT_QUALIFIED")
    # This local-only inspector never admits a remote lab on self-declarations.
    return {"status": "BLOCKED_ENVIRONMENT" if failures else "REQUIRES_TWO_HOST_LIVE_AUDIT",
            "qualified_for_D078": False, "blockers": failures,
            "measurement_started": False, "performance_verdict": "NOT_RUN"}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--seed", type=int, default=20261228)
    args = parser.parse_args()
    output = args.output.resolve()
    if not output.is_relative_to(ROOT / "artifacts") or output == ROOT / "artifacts":
        parser.error("output must be a fresh directory inside artifacts/")
    if output.exists():
        parser.error("output exists; preserve evidence and choose a fresh directory")
    output.mkdir(parents=True)
    plan, facts = run_plan(args.seed), local_environment()
    manifest = {"created_utc": dt.datetime.now(dt.timezone.utc).isoformat(),
                "head": subprocess.check_output(["git", "-C", str(ROOT), "rev-parse", "HEAD"]).decode().strip(),
                "plan": plan, "local_environment": facts, "admission": admission(facts),
                "load_tool": "NOT_IMPLEMENTED_OR_QUALIFIED_BY_THIS_PLANNER",
                "publication": "NOT_AUTHORIZED", "performance_gate": "DISABLED"}
    target = output / "plan-and-admission.json"
    target.write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n")
    print(json.dumps({"path": str(target), "sha256": hashlib.sha256(target.read_bytes()).hexdigest(),
                      "short_runs": len(plan["short_runs"]), "admission": manifest["admission"]}, indent=2))


if __name__ == "__main__":
    main()
