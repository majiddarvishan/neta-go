#!/usr/bin/env python3
"""Capture local R5-tool correctness evidence; never execute the R5 campaign."""
import argparse
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import selectors
import subprocess
import sys
import time

ROOT = Path(__file__).resolve().parents[2]
REFERENCE = "4ac9974e6a55fb84804657ee181d6f4ab324aa2f"


def digest(path):
    h = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b""):
            h.update(chunk)
    return {"bytes": path.stat().st_size, "sha256": h.hexdigest()}


def inputs():
    names = subprocess.check_output(["git", "ls-files", "--cached", "--others", "--exclude-standard", "-z"], cwd=ROOT).decode().split("\0")
    return {name: digest(ROOT / name) for name in sorted(set(names)) if name and (name.endswith(".go") or name.endswith(".py") or Path(name).name in ("go.mod", "go.sum", "Makefile") or name.startswith("scripts/ci/") and name.endswith(".sh")) and (ROOT / name).is_file()}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    output = args.output.resolve()
    if output.parent != ROOT / "artifacts":
        parser.error("use a fresh immediate child of artifacts/")
    output.mkdir(parents=True, exist_ok=False)
    env = dict(os.environ, GOWORK="off", GOPROXY="off", GOTOOLCHAIN="local", GOMAXPROCS="2")
    env.setdefault("GOCACHE", "/tmp/neta-go-gocache")
    steps = []
    record = {"schema": 1, "created_utc": dt.datetime.now(dt.timezone.utc).isoformat(),
              "head": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT).decode().strip(),
              "inputs_before": inputs(), "steps": steps, "scope": "LOCAL_TOOL_CORRECTNESS_ONLY",
              "actual_R5_execution": "NOT_RUN", "performance_gate": "DISABLED"}

    def run(name, command, timeout=300):
        log = output / (name + ".log")
        start = dt.datetime.now(dt.timezone.utc).isoformat()
        with log.open("xb") as stream:
            result = subprocess.run(command, cwd=ROOT, env=env, stdout=stream, stderr=subprocess.STDOUT, timeout=timeout)
        step = {"name": name, "command": command, "start_utc": start,
                "end_utc": dt.datetime.now(dt.timezone.utc).isoformat(), "exit": result.returncode,
                "log": log.name, **digest(log)}
        steps.append(step)
        if result.returncode:
            raise RuntimeError(f"{name} failed: exit {result.returncode}; evidence retained")
        print(name + ": PASS", flush=True)

    def listening(process):
        selector = selectors.DefaultSelector()
        selector.register(process.stdout, selectors.EVENT_READ)
        try:
            if not selector.select(10):
                raise RuntimeError("local server did not announce listening")
            line = process.stdout.readline()
            row = json.loads(line)
            if row.get("listening") is not True:
                raise RuntimeError("invalid server announcement: " + repr(line))
            return row["address"]
        finally:
            selector.close()

    try:
        production = subprocess.check_output(["git", "ls-tree", "-r", "--name-only", REFERENCE, "internal/core", "internal/wire"], cwd=ROOT).decode().splitlines()
        reference_files = {}
        for name in production:
            if name.endswith(".go") and not name.endswith("_test.go"):
                original = subprocess.check_output(["git", "show", REFERENCE + ":" + name], cwd=ROOT)
                if original != (ROOT / name).read_bytes():
                    raise RuntimeError("pinned reference source differs: " + name)
                reference_files[name] = hashlib.sha256(original).hexdigest()
        record["reference_source"] = {"sha": REFERENCE, "files": reference_files}
        run("tool-tests", ["go", "test", "-json", "-count=1", "-timeout=90s", "./internal/r5", "./cmd/r5"])
        run("tool-race-shuffle", ["go", "test", "-json", "-race", "-shuffle=20261228", "-count=20", "-timeout=120s", "./internal/r5", "./cmd/r5"])
        for name in ("test_r5_plan.py", "test_r5_assess.py", "test_r5_reconcile.py", "test_r5_single_host.py"):
            run(name[:-3], [sys.executable, "-I", "-B", "scripts/qualification/" + name])
        run("make-ci", ["make", "ci"], timeout=600)
        binary = output / "r5"
        run("build", ["go", "build", "-trimpath", "-o", str(binary), "./cmd/r5"])
        record["binary"] = digest(binary)
        record["smokes"] = []
        for index, (implementation, mode, workload) in enumerate((("candidate", "P", "async"), ("candidate", "M", "async"), ("candidate", "T", "async"), ("reference", "P", "async"), ("reference", "M", "async"), ("candidate", "T", "mixed"), ("candidate", "T", "bidirectional"))):
            run_id = f"{output.name}-smoke-{index}"
            common = [str(binary), "--run-id=" + run_id, "--scope=local", "--implementation=" + implementation, "--mode=" + mode, "--workload=" + workload, "--sessions=10", "--rate=200", "--duration=100ms", "--warmup=10ms", "--drain=1s"]
            server_dir, client_dir = ROOT / "artifacts" / (run_id + "-B"), ROOT / "artifacts" / (run_id + "-A")
            barrier = output / f"release-{index}"
            if workload == "bidirectional":
                common.append("--finish-barrier=" + str(barrier))
            with (output / (f"server-{index}.stderr.log")).open("xb") as errors:
                process = subprocess.Popen(common + ["--role=server", "--address=127.0.0.1:0", "--serve-for=700ms", "--output=" + str(server_dir)], cwd=ROOT, env=env, stdout=subprocess.PIPE, stderr=errors, bufsize=0)
                try:
                    address = listening(process)
                    client_command = common + ["--role=client", "--address=" + address, "--output=" + str(client_dir)]
                    if workload != "bidirectional":
                        run("client-smoke-" + str(index), client_command)
                    else:
                        with (output / f"client-{index}.stderr.log").open("xb") as client_errors:
                            client = subprocess.Popen(client_command, cwd=ROOT, env=env, stdout=subprocess.PIPE, stderr=client_errors, bufsize=0)
                            try:
                                for participant in (process, client):
                                    deadline = time.monotonic() + 10
                                    while True:
                                        selector = selectors.DefaultSelector()
                                        selector.register(participant.stdout, selectors.EVENT_READ)
                                        try:
                                            if not selector.select(max(0, deadline - time.monotonic())):
                                                raise RuntimeError("finish barrier participant timed out")
                                            line = participant.stdout.readline()
                                        finally:
                                            selector.close()
                                        if not line:
                                            raise RuntimeError("finish barrier participant exited early")
                                        if json.loads(line).get("load_finished") is True:
                                            break
                                barrier.touch(exist_ok=False)
                                client_stdout, _ = client.communicate(timeout=10)
                                (output / f"client-{index}.stdout.log").write_bytes(client_stdout)
                                if client.returncode:
                                    raise RuntimeError("bidirectional client failed")
                            finally:
                                if client.poll() is None:
                                    client.terminate()
                                    try:
                                        client.wait(timeout=10)
                                    except subprocess.TimeoutExpired:
                                        client.kill()
                                        client.wait()
                    stdout, _ = process.communicate(timeout=10)
                    (output / f"server-{index}.stdout.log").write_bytes(stdout)
                    if process.returncode:
                        raise RuntimeError("server smoke failed: " + str(index))
                finally:
                    if process.poll() is None:
                        process.terminate()
                        try:
                            process.wait(timeout=10)
                        except subprocess.TimeoutExpired:
                            process.kill()
                            process.wait()
            for directory in (server_dir, client_dir):
                manifest = json.loads((directory / "manifest.json").read_text())
                if manifest["error"] or manifest["recorder"]["dropped"] or manifest["recorder"]["write_errors"]:
                    raise RuntimeError("incomplete smoke capture: " + str(directory))
                for phase in manifest["generator"] or []:
                    if phase["planned"] != phase["unique_success"] or phase["pending"] or phase["unoffered"] or phase["direct_rejects"]:
                        raise RuntimeError("smoke accounting mismatch: " + str(directory))
                for name, expected in manifest["files"].items():
                    if digest(directory / name) != expected:
                        raise RuntimeError("smoke digest mismatch")
            result = output / f"reconcile-{index}.json"
            run("reconcile-smoke-" + str(index), [sys.executable, "-I", "-B", "scripts/qualification/r5_reconcile.py", "--a", str(client_dir), "--b", str(server_dir), "--output", str(result), "--chunk-records", "7", "--fan-in", "3"])
            reconciled = json.loads(result.read_text())
            if not reconciled["raw_acquisition"]["verified"] or reconciled["verdict"] != "INCONCLUSIVE":
                raise RuntimeError("local smoke raw validation failed or claimed performance qualification")
            for stream in reconciled["streams"]:
                counts = stream["counts"]
                if counts["planned"] != counts["unique_success"] or any(counts[key] for key in ("unoffered", "direct_rejects", "wrong_responses", "duplicate_responses", "timeouts", "busy", "unexpected_disconnects")):
                    raise RuntimeError("raw smoke reconciliation mismatch")
                if stream["latency_ns"]["one_way"]["available"]:
                    raise RuntimeError("local smoke fabricated one-way clock evidence")
            record["smokes"].append({"implementation": implementation, "mode": mode, "workload": workload, "A": str(client_dir.relative_to(ROOT)), "B": str(server_dir.relative_to(ROOT)), "result": result.name, "result_digest": digest(result)})
        dry = ROOT / "artifacts" / (output.name + "-dry-120k")
        run("dry-120k-diagnostic", [str(binary), "--role=dry", "--run-id=" + output.name + "-dry", "--output=" + str(dry), "--rate=120000", "--duration=250ms", "--recorder-capacity=65536"])
        record["dry_diagnostic"] = {"path": str(dry.relative_to(ROOT)), "duration_seconds": 0.25, "requests": 30000, "expected_events": 150000, "qualification": "NOT_ESTABLISHED_BY_SHORT_LOCAL_DIAGNOSTIC"}
        record["status"] = "PASS_LOCAL_TOOL_CHECKS"
    except BaseException as error:
        record["status"] = "FAILED_OR_INTERRUPTED"
        record["error"] = str(error)
        raise
    finally:
        record["inputs_after"] = inputs()
        record["inputs_stable"] = record["inputs_before"] == record["inputs_after"]
        if not record["inputs_stable"]:
            record["status"] = "INPUTS_CHANGED_INCONCLUSIVE"
        record["finished_utc"] = dt.datetime.now(dt.timezone.utc).isoformat()
        (output / "manifest.json").write_text(json.dumps(record, indent=2, sort_keys=True) + "\n")
    if record["status"] != "PASS_LOCAL_TOOL_CHECKS":
        raise SystemExit(1)


if __name__ == "__main__":
    main()
