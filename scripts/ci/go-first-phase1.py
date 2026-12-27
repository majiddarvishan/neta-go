#!/usr/bin/env python3
import argparse
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess

REFERENCE = "4ac9974e6a55fb84804657ee181d6f4ab324aa2f"
REFERENCE_PROTOCOL_SUITE_COMMIT = "173530436725db9142ad865ea782c316b92caa2f"
REFERENCE_PROTOCOL_SUITE = "test/phase1/protocol_test.go"
ROOT = Path(__file__).resolve().parents[2]
SUITE = ("internal/wire/phase1_contract_test.go", REFERENCE_PROTOCOL_SUITE)
REQUIRED_TESTS = {
    "github.com/majiddarvishan/neta-go/internal/wire": {
        "TestPhase1IndependentBindVectors", "TestPhase1BindNULAndDirection",
        "TestPhase1IndependentControlVectors", "TestPhase1IndependentLengthBoundaries",
    },
    "github.com/majiddarvishan/neta-go/test/phase1": {
        "TestPhase1LiveIndependentPeer", "TestPhase1LiveBusyAndUnsupportedPeer",
        "TestPhase1LiveRejectMalformedFrames", "TestPhase1LiveBusyCompletion",
        "TestPhase1LiveRejectLengths", "TestPhase1LiveRejectBind", "TestPhase1Unidirectional",
    },
}


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def git(*args):
    return subprocess.check_output(["git", "-C", str(ROOT), *args])


def reference_suite_inputs():
    return {name: git("show", REFERENCE_PROTOCOL_SUITE_COMMIT + ":" + name)
            if name == REFERENCE_PROTOCOL_SUITE else (ROOT / name).read_bytes()
            for name in SUITE}


def inventory(folder):
    paths = sorted(p for p in folder.rglob("*") if p.is_file() and
                   (p.suffix == ".go" or p.name in ("go.mod", "go.sum", "Makefile") or
                    p.relative_to(folder).parts[0] in ("scripts", "testdata")))
    return {str(p.relative_to(folder)): digest(p) for p in paths}


def identity(files):
    return hashlib.sha256(json.dumps(files, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


def snapshot(revision, destination):
    git("worktree", "add", "--detach", str(destination), revision)
    return subprocess.check_output(["git", "-C", str(destination), "rev-parse", "HEAD"]).decode().strip()


def overlay_inputs(working):
    tracked = git("ls-files", "--cached", "--others", "--exclude-standard", "-z").decode().split("\0")
    for name in filter(None, tracked):
        source = ROOT / name
        if source.is_file() and (source.suffix == ".go" or source.name in ("go.mod", "go.sum", "Makefile") or
                                 Path(name).parts[0] in ("scripts", "testdata")):
            target = working / name
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(source, target)
    for name in inventory(working):
        if not (ROOT / name).is_file():
            (working / name).unlink()


def main():
    parser = argparse.ArgumentParser(description="Bounded phase-one correctness evidence; no load or performance qualification")
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    now = dt.datetime.now(dt.timezone.utc)
    output = (args.output or ROOT / "artifacts" / ("go-first-phase1-" + now.strftime("%Y%m%dT%H%M%SZ"))).resolve()
    if not output.is_relative_to(ROOT / "artifacts"):
        parser.error("output must be a new directory inside artifacts/")
    if output.exists():
        parser.error("output already exists; preserve earlier evidence and choose a new directory")
    if git("rev-parse", "v1.3.0^{}").decode().strip() != REFERENCE:
        parser.error("v1.3.0 does not resolve to the approved reference")
    for name in SUITE:
        if not (ROOT / name).is_file():
            parser.error("missing phase-one test input: " + name)
    reference_suite = reference_suite_inputs()
    output.mkdir(parents=True)
    env = os.environ.copy()
    for key in list(env):
        if key.startswith("NETA_"):
            del env[key]
    env.update(GOWORK="off", GOPROXY="off", GOTOOLCHAIN="local", GOMAXPROCS="2")
    go = env.get("GO", "go")
    manifest = {
        "schema": 1, "started_utc": now.isoformat(), "reference_sha": REFERENCE,
        "workspace_head": git("rev-parse", "HEAD").decode().strip(),
        "workspace_status": git("status", "--short").decode(),
        "scope": "independent reference/current protocol correctness with API-specific suites; no performance qualification",
        "environment": {"os": platform.system(), "kernel": platform.release(),
                        "machine": platform.machine(), "logical_cpus": os.cpu_count(),
                        "affinity_cpus": sorted(os.sched_getaffinity(0)),
                        "meminfo": Path("/proc/meminfo").read_text(),
                        "cpuinfo": Path("/proc/cpuinfo").read_text(),
                        "build_env": {key: env.get(key) for key in ("GOWORK", "GOPROXY", "GOTOOLCHAIN", "GOMAXPROCS", "GOFLAGS", "CGO_ENABLED", "GOGC", "GOMEMLIMIT")}},
        "network": {"transport": "TCP", "path": "127.0.0.1 loopback, one host", "two_host_10g": "NOT_CHECKED", "clock_error_bound": "NOT_MEASURED"},
        "cpp_golden": "pinned Pinex 1.5.0 f7bd1eb779baff0d10e624f20522df345e6ee747; V1 only",
        "cpp_live": "NOT_CHECKED: no pinned peer supplied; golden and raw TCP are not C++ live evidence",
        "performance": "NOT_RUN", "performance_gate": "DISABLED", "qualification": "INCONCLUSIVE",
        "suite_files": {name: digest(ROOT / name) for name in SUITE},
        "reference_protocol_suite_commit": REFERENCE_PROTOCOL_SUITE_COMMIT,
        "reference_suite_files": {
            name: {"sha256": hashlib.sha256(content).hexdigest(),
                   "source": "git-object" if name == REFERENCE_PROTOCOL_SUITE else "workspace",
                   "commit": REFERENCE_PROTOCOL_SUITE_COMMIT if name == REFERENCE_PROTOCOL_SUITE else None}
            for name, content in reference_suite.items()
        },
        "runner_sha256": digest(Path(__file__)), "stages": [], "status": "INCOMPLETE",
    }

    def save():
        (output / "manifest.json").write_text(json.dumps(manifest, indent=2, ensure_ascii=False) + "\n")

    def stage(name, command, folder, timeout=600):
        record = {"name": name, "command": command, "cwd": str(folder), "status": "INCOMPLETE",
                  "started_utc": dt.datetime.now(dt.timezone.utc).isoformat(), "log": name + ".log"}
        manifest["stages"].append(record)
        save()
        print("START " + name, flush=True)
        with (output / record["log"]).open("w") as log:
            try:
                completed = subprocess.run(command, cwd=folder, env=env, stdout=log, stderr=subprocess.STDOUT, timeout=timeout)
                record["exit_code"] = completed.returncode
                record["status"] = "PASS" if completed.returncode == 0 else "FAIL"
            except subprocess.TimeoutExpired:
                record["status"] = "TIMEOUT"
                raise
            finally:
                record["finished_utc"] = dt.datetime.now(dt.timezone.utc).isoformat()
                record["log_sha256"] = digest(output / record["log"])
                save()
        print(record["status"] + " " + name, flush=True)
        if record["status"] != "PASS":
            raise RuntimeError("failed stage " + name + "; inspect " + str(output / record["log"]))

    def protocol_stage(label, folder, race):
        name = label + ("-protocol-race" if race else "-protocol")
        count = 10 if race else 1
        flags = ["-race"] if race else []
        stage(name, [go, "test", "-json", *flags, "-count=" + str(count), "-timeout=180s", "-run", "^TestPhase1", "./internal/wire", "./test/phase1"], folder)
        events = [json.loads(line) for line in (output / (name + ".log")).read_text().splitlines()]
        passed = {}
        for event in events:
            if event["Action"] in ("skip", "fail"):
                raise RuntimeError("protocol evidence contains skipped/failed tests: " + name)
            if event["Action"] == "pass" and "Test" in event and "/" not in event["Test"]:
                key = (event["Package"], event["Test"])
                passed[key] = passed.get(key, 0) + 1
        for package, names in REQUIRED_TESTS.items():
            for test in names:
                if passed.get((package, test)) != count:
                    raise RuntimeError("missing required test repetitions: " + name + " " + test)
        manifest["stages"][-1]["top_level_test_passes"] = sum(passed.values())
        manifest["stages"][-1]["skipped_tests"] = 0
        save()

    save()
    try:
        reference, working = output / "reference", output / "working"
        manifest["reference_snapshot_sha"] = snapshot(REFERENCE, reference)
        manifest["working_snapshot_sha"] = snapshot("HEAD", working)
        manifest["snapshot_method"] = "detached git worktrees; reference-ci before adding test-only suite"
        if manifest["reference_snapshot_sha"] != REFERENCE or manifest["working_snapshot_sha"] != manifest["workspace_head"]:
            raise RuntimeError("snapshot source identity mismatch")
        overlay_inputs(working)
        manifest["reference_inputs"] = inventory(reference)
        manifest["working_inputs"] = inventory(working)
        for key in ("reference_inputs", "working_inputs"):
            manifest[key + "_sha256"] = identity(manifest[key])
        runtime = lambda entries: {name: sha for name, sha in entries.items() if name.endswith(".go") and not name.endswith("_test.go") and name.startswith(("internal/core/", "internal/wire/", "neta.go"))}
        manifest["production_go_unchanged"] = runtime(manifest["reference_inputs"]) == runtime(manifest["working_inputs"])
        stage("toolchain", [go, "env", "-json"], working)
        stage("compiler", [env.get("CXX", "g++"), "--version"], working)
        stage("capture-tool-tests", ["python3", "-I", "-B", "scripts/ci/test_go_first_phase1.py"], working)
        stage("reference-ci", ["make", "ci"], reference)
        for name, content in reference_suite.items():
            target = reference / name
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(content)
        manifest["reference_with_suite_inputs_sha256"] = identity(inventory(reference))
        for label, folder in (("reference", reference), ("working", working)):
            protocol_stage(label, folder, race=False)
            protocol_stage(label, folder, race=True)
            binary = output / (label + "-protocol.test")
            stage(label + "-build", [go, "test", "-c", "-o", str(binary), "./test/phase1"], folder)
            manifest[label + "_test_binary_sha256"] = digest(binary)
            stage(label + "-build-id", [go, "tool", "buildid", str(binary)], folder)
        stage("working-ci", ["make", "ci"], working)
        unchanged = all(digest(ROOT / name) == sha for name, sha in manifest["suite_files"].items())
        if not unchanged:
            raise RuntimeError("phase-one suite changed during capture")
        if inventory(working) != manifest["working_inputs"]:
            raise RuntimeError("working snapshot build inputs changed during capture")
        manifest["status"] = "PASS_LOCAL_CORRECTNESS_ONLY"
    except Exception as error:
        manifest["status"] = "INCOMPLETE"
        manifest["error"] = str(error)
        raise
    finally:
        manifest["finished_utc"] = dt.datetime.now(dt.timezone.utc).isoformat()
        save()
        print("Evidence: " + str(output), flush=True)


if __name__ == "__main__":
    main()
