#!/usr/bin/env python3
"""Capture phase 601 correctness and migration evidence, separately from R5."""
import argparse
from collections import Counter
import datetime as dt
import hashlib
import io
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import tarfile
import time

ROOT = Path(__file__).resolve().parents[2]
REFERENCE = "4ac9974e6a55fb84804657ee181d6f4ab324aa2f"


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def git(*args):
    return subprocess.check_output(["git", "-C", str(ROOT), *args])


def inventory():
    names = git("ls-files", "--cached", "--others", "--exclude-standard", "-z").decode().split("\0")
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
        if event.get("Action") in ("skip", "fail"):
            raise ValueError("a test/package was skipped or failed")
    if actions["run"] != actions["pass"] or not actions["run"]:
        raise ValueError("missing or unmatched test events")
    for (_, name), count in actions["run"].items():
        expected = 1 if name.startswith("Example") else repeats
        if count != expected:
            raise ValueError(f"unexpected repetitions: {name}: {count}, expected {expected}")
    keys = set(actions["run"])
    # t.Run may put multiple slash components in one name without emitting
    # intermediate parent tests. Every ancestor is a parent, not just rsplit.
    parents = {(pkg, "/".join(name.split("/")[:depth]))
               for pkg, name in keys for depth in range(1, len(name.split("/")))}
    return {"top_level": sum(count for (_, name), count in actions["run"].items() if "/" not in name),
            "leaves": sum(count for key, count in actions["run"].items() if key not in parents),
            "phase6_names": sorted(name for (_, name) in keys if name.startswith("TestPhase6") and "/" not in name),
            "skip": 0, "fail": 0}


def reference_snapshot(output):
    if git("rev-parse", "v1.3.0^{}").decode().strip() != REFERENCE:
        raise ValueError("immutable comparison reference mismatch")
    archive = git("archive", "--format=tar", REFERENCE)
    path = output / "reference-source.tar"
    path.write_bytes(archive)
    destination = output / "reference-source"
    destination.mkdir()
    runtime_files = {}
    with tarfile.open(fileobj=io.BytesIO(archive)) as bundle:
        for member in bundle.getmembers():
            name = Path(member.name)
            if name.is_absolute() or ".." in name.parts or member.issym() or member.islnk():
                raise ValueError("unsafe reference archive path")
            target = destination / name
            if member.isdir():
                target.mkdir(parents=True, exist_ok=True)
            elif member.isfile():
                target.parent.mkdir(parents=True, exist_ok=True)
                data = bundle.extractfile(member).read()
                target.write_bytes(data)
                if member.name.startswith("internal/core/") or (member.name.startswith("internal/wire/") and member.name.endswith(".go") and not member.name.endswith("_test.go")):
                    if (ROOT / name).read_bytes() != data:
                        raise ValueError("reference peer source drift: " + member.name)
                    runtime_files[member.name] = hashlib.sha256(data).hexdigest()
    if not runtime_files:
        raise ValueError("missing reference runtime")
    return destination, {"sha": REFERENCE, "archive_sha256": digest(path),
                         "core_tree": git("rev-parse", REFERENCE + ":internal/core").decode().strip(),
                         "verified_peer_files": runtime_files,
                         "public_facade_sha256": digest(destination / "neta.go")}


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
    expected = sorted({name for path in (ROOT / "test/phase6").glob("*_test.go")
                       for name in re.findall(r"^func (TestPhase6\w+)\(", path.read_text(), re.M)})
    before = inventory()
    manifest = {"schema": 1, "started_utc": dt.datetime.now(dt.timezone.utc).isoformat(),
                "head": git("rev-parse", "HEAD").decode().strip(), "branch": git("branch", "--show-current").decode().strip(),
                "worktree_status": git("status", "--short").decode(), "inputs_before": before,
                "input_fingerprint": identity(before), "expected_phase6_tests": expected,
                "go_version": subprocess.check_output([go, "version"], env=env).decode().strip(),
                "environment": {key: env[key] for key in ("GOWORK", "GOPROXY", "GOTOOLCHAIN", "GOMAXPROCS", "GOCACHE")},
                "steps": [], "binaries": [], "status": "IN_PROGRESS",
                "performance": "NOT_RUN", "performance_gate": "DISABLED", "cpp_live": "NOT_CHECKED"}

    def stage(name, command, repeats=None, required_names=None):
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
            if required_names is not None and step["counts"]["phase6_names"] != required_names:
                raise ValueError("phase-six public test inventory mismatch")
        if inventory() != before:
            raise ValueError("build inputs changed during capture")
        print(name + ": PASS", flush=True)

    def binary(label, path):
        manifest["binaries"].append({"label": label, "path": str(path.relative_to(output)),
                                     "sha256": digest(path),
                                     "build_id": subprocess.check_output([go, "tool", "buildid", str(path)], env=env).decode().strip(),
                                     "purpose": "correctness/migration consumer; not an R5 load endpoint"})

    try:
        reference, manifest["reference"] = reference_snapshot(output)
        stage("public-migration", [go, "test", "-json", "-count=1", "-timeout=90s", "./test/phase6"], 1, expected)
        stage("race-shuffle", [go, "test", "-json", "-race", "-shuffle=20261228", "-count=20", "-timeout=300s", "./internal/gofirst", "./test/phase1", "./test/phase2", "./test/phase4", "./test/phase6"], 20, expected)
        stage("make-ci", ["make", "ci"])
        stage("capture-tool-tests", ["python3", "-I", "-B", "scripts/ci/test_go_first_phase1.py"])
        stage("phase6-capture-tool-tests", ["python3", "-I", "-B", "scripts/ci/test_go_first_phase6.py"])
        stage("r5-plan-tests", ["python3", "-I", "-B", "scripts/qualification/test_r5_plan.py"])
        stage("r5-assessment-tests", ["python3", "-I", "-B", "scripts/qualification/test_r5_assess.py"])
        stage("cluster-race", [go, "-C", "examples/cluster", "test", "-race", "-count=1", "./..."])
        stage("custom-logger-build", [go, "-C", "examples/custom-logger", "test", "-count=1", "./..."])
        stage("example-dev-smoke", ["bash", "scripts/ci/examples-dev-smoke.sh"])
        for variant, library in (("reference", reference), ("candidate", ROOT)):
            consumer = output / (variant + "-consumer")
            consumer.mkdir()
            (consumer / "go.mod").write_text("module migration-consumer\n\ngo 1.23\n\nrequire github.com/majiddarvishan/neta-go v0.0.0\nreplace github.com/majiddarvishan/neta-go => " + json.dumps(str(library)) + "\n")
            (consumer / "consumer_test.go").write_bytes((ROOT / "testdata/migration" / (variant + "_consumer_test.go.txt")).read_bytes())
            executable = consumer / "consumer.test"
            stage(variant + "-consumer-build", [go, "-C", str(consumer), "test", "-c", "-buildvcs=false", "-trimpath", "-o", str(executable), "."])
            binary(variant + "-consumer", executable)
            stage(variant + "-consumer-run", [go, "tool", "test2json", "-p", variant + "-consumer", str(executable), "-test.v=test2json", "-test.run=^TestMigrationConsumer$"], 1)
        executable = output / "candidate-interop.test"
        stage("candidate-interop-build", [go, "test", "-c", "-buildvcs=false", "-trimpath", "-o", str(executable), "./test/phase6"])
        binary("candidate-interop", executable)
        stage("r5-local-admission", ["python3", "-I", "-B", "scripts/qualification/r5_plan.py", "--output", str(output / "r5-plan")])
        plan = output / "r5-plan/plan-and-admission.json"
        manifest["r5_preflight"] = {"path": str(plan.relative_to(output)), "sha256": digest(plan),
                                     "admission": json.loads(plan.read_text())["admission"]}
        manifest["status"] = "PASS_LOCAL_601_R5_BLOCKED_ENVIRONMENT"
    except BaseException as exc:
        manifest.update(status="FAIL", error=str(exc))
        raise
    finally:
        manifest.update(finished_utc=dt.datetime.now(dt.timezone.utc).isoformat(), inputs_after=inventory())
        (output / "manifest.json").write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n")
    print("Manifest: " + str(output / "manifest.json"), flush=True)


if __name__ == "__main__":
    main()
