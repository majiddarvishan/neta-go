#!/usr/bin/env python3
"""Capture bounded Go-first phase-four correctness evidence on fixed inputs."""
import argparse
from collections import Counter
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import time

ROOT = Path(__file__).resolve().parents[2]


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def git(*args):
    return subprocess.check_output(["git", "-C", str(ROOT), *args]).decode().strip()


def inventory():
    names = git("ls-files", "--cached", "--others", "--exclude-standard", "-z").split("\0")
    return {name: digest(ROOT / name) for name in sorted(set(filter(None, names)))
            if (ROOT / name).is_file() and (Path(name).suffix == ".go" or
                Path(name).name in ("go.mod", "go.sum", "Makefile") or
                Path(name).parts[0] in ("scripts", "testdata"))}


def identity(files):
    return hashlib.sha256(json.dumps(files, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


def test_counts(path, repeats):
    actions = {key: Counter() for key in ("run", "pass", "skip", "fail")}
    for line in path.read_text().splitlines():
        event = json.loads(line)
        if "Test" in event and event.get("Action") in actions:
            actions[event["Action"]][(event["Package"], event["Test"])] += 1
    if actions["skip"] or actions["fail"] or actions["run"] != actions["pass"] or not actions["run"]:
        raise ValueError("missing, skipped, failed or unmatched test events")
    for (_, name), count in actions["run"].items():
        expected = 1 if name.startswith("Example") else repeats
        if count != expected:
            raise ValueError(f"unexpected repetitions: {name}: {count}, expected {expected}")
    keys = set(actions["run"])
    parents = {(pkg, name.rsplit("/", 1)[0]) for pkg, name in keys if "/" in name}
    return {"top_level": sum(count for (_, name), count in actions["run"].items() if "/" not in name),
            "leaves": sum(count for key, count in actions["run"].items() if key not in parents),
            "phase4_top_level": sum(count for (_, name), count in actions["run"].items() if name.startswith("TestPhase4") and "/" not in name),
            "phase4_leaves": sum(count for key, count in actions["run"].items() if key[1].startswith("TestPhase4") and key not in parents),
            "phase4_names": sorted(name for (_, name) in keys if name.startswith("TestPhase4") and "/" not in name),
            "skip": 0, "fail": 0}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    output = args.output.resolve()
    if not output.is_relative_to(ROOT / "artifacts") or output == ROOT / "artifacts":
        parser.error("output must be a new directory under artifacts/")
    if output.exists():
        parser.error("output exists; preserve evidence and choose a fresh directory")
    output.mkdir(parents=True)
    env = {key: value for key, value in os.environ.items() if not key.startswith("NETA_")}
    env.update(GOWORK="off", GOPROXY="off", GOTOOLCHAIN="local", GOMAXPROCS="2")
    env.setdefault("GOCACHE", "/tmp/neta-go-gocache")
    go = env.get("GO", "go")
    expected = sorted({name for path in (ROOT / "internal/gofirst").glob("*_test.go")
                       for name in re.findall(r"^func (TestPhase4\w+)\(", path.read_text(), re.M)})
    before = inventory()
    manifest = {"schema": 1, "started_utc": dt.datetime.now(dt.timezone.utc).isoformat(),
                "head": git("rev-parse", "HEAD"), "branch": git("branch", "--show-current"),
                "worktree_status": git("status", "--short"), "inputs_before": before,
                "input_fingerprint": identity(before), "expected_phase4_tests": expected,
                "go_version": subprocess.check_output([go, "version"], env=env).decode().strip(),
                "environment": {key: env[key] for key in ("GOWORK", "GOPROXY", "GOTOOLCHAIN", "GOMAXPROCS", "GOCACHE")},
                "steps": [], "status": "IN_PROGRESS"}
    stages = [
        ("focused", [go, "test", "-json", "-count=1", "-timeout=180s", "./internal/gofirst", "-run", "^TestPhase4"], 1),
        ("race-shuffle", [go, "test", "-json", "-race", "-shuffle=20261228", "-count=20", "-timeout=300s", "./internal/gofirst", "./test/phase1", "./test/phase2", "./test/phase4"], 20),
        ("make-ci", ["make", "ci"], None),
        ("capture-tool-tests", ["python3", "-I", "-B", "scripts/ci/test_go_first_phase1.py"], None),
        ("cluster-race", [go, "-C", "examples/cluster", "test", "-race", "-count=1", "./..."], None),
        ("custom-logger-build", [go, "-C", "examples/custom-logger", "test", "-count=1", "./..."], None),
        ("example-dev-smoke", ["bash", "scripts/ci/examples-dev-smoke.sh"], None),
    ]
    try:
        for name, command, repeats in stages:
            print("Running " + name, flush=True)
            log = output / (name + ".log")
            started = time.monotonic()
            step = {"name": name, "command": command, "started_utc": dt.datetime.now(dt.timezone.utc).isoformat()}
            manifest["steps"].append(step)
            with log.open("wb") as stream:
                process = subprocess.Popen(command, cwd=ROOT, env=env, stdout=stream, stderr=subprocess.STDOUT, start_new_session=True)
                try:
                    step["exit_code"] = process.wait(timeout=600)
                except BaseException:
                    os.killpg(process.pid, signal.SIGKILL)
                    process.wait()
                    raise
            step.update(seconds=round(time.monotonic() - started, 3), log=log.name, sha256=digest(log))
            if step["exit_code"] != 0:
                raise ValueError(f"{name} failed: see {log}")
            if repeats is not None:
                step["counts"] = test_counts(log, repeats)
                if step["counts"]["phase4_names"] != expected:
                    raise ValueError("phase-four test inventory mismatch")
            if inventory() != before:
                raise ValueError("build inputs changed during capture")
            print(name + ": PASS", flush=True)
        manifest["status"] = "PASS_LOCAL_PHASE4"
    except BaseException as exc:
        manifest.update(status="FAIL", error=str(exc))
        raise
    finally:
        manifest.update(finished_utc=dt.datetime.now(dt.timezone.utc).isoformat(), inputs_after=inventory())
        (output / "manifest.json").write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n")
    print("Manifest: " + str(output / "manifest.json"), flush=True)


if __name__ == "__main__":
    main()
