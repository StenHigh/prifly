"""Run the approved public source snapshot inside the temporary Colab CPU VM."""

import hashlib
import json
import math
import os
from pathlib import Path
import pwd
import re
import shutil
import subprocess
import tarfile
import tempfile
import time
from urllib.request import urlopen


MAX_STREAM_BYTES = 192 * 1024

PERMISSION_TESTS = (
    "TestWorktreeRemovalFailureNamesTheClaimAndGitsReason",
    "TestUnavailableBlobStoreAtSettlementIsAnAuthorityFailure",
    "TestCleanupRemovesOnlyOwnedWorkspace",
)
CLI_PERMISSION_TESTS = (
    "TestCLIProjectSchemaMigrationIsExplicitReviewedAndSerializedAtTen",
    "TestProjectOwnedNamingChangedAfterSummaryBeforePreflight",
    "TestProjectOwnedNamingClosedWorkflowBeforeEffects",
    "TestProjectOwnedNamingNamespaceAndFlagRefusals",
    "TestProjectOwnedNamingRecoveryFromTechnicalFailure",
    "TestProjectOwnedNamingRefusalsAndPathGuards",
    "TestProjectOwnedNamingRepeatIgnoresFlagOrder",
    "TestProjectOwnedNamingReviewFreshnessAndPersistedStart",
    "TestProjectOwnedNamingSnapshotOverflowBeforeStartEffects",
    "TestProjectOwnedNamingSourceSnapshotAfterHandover",
    "TestProjectOwnedNamingSourceSnapshotAfterPolicyRemoval",
    "TestProjectOwnedNamingUnifiedCompositionAndQueue",
)
FOCUSED_SUITES = {
    "go-smoke": ("./internal/flow", ("TestConciseWorkflowYAMLCompilesToTheSameRevision",)),
    "go-permissions": ("./internal/runtime", PERMISSION_TESTS),
    "go-cli-permissions": ("./cmd/prifly", CLI_PERMISSION_TESTS),
}


# Keep these signals in sync with Core's recovered report validation.
GO_PACKAGE = re.compile(r"^ok[ \t]+\S+[ \t]+\d+(?:\.\d+)?s(?:[ \t]|$)", re.ASCII)
GO_PASS = re.compile(r"^--- PASS: (\w+) ", re.ASCII)
GO_FAILURE = re.compile(
    r"^(?:FAIL(?:\s|$)|--- FAIL:|make(?:\[\d+\])?: \*\*\*|panic:|fatal error:|"
    r"Traceback \(most recent call last\):)|checksum mismatch|SECURITY ERROR", re.ASCII
)
GO_MODULE = r"[A-Za-z0-9._~+/-]+"
GO_VERSION = r"v[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?(?:\+incompatible)?"
GO_PROGRESS = re.compile(
    rf"go: (?:(?:downloading|extracting) {GO_MODULE} {GO_VERSION}|"
    rf"finding module for package {GO_MODULE}|found {GO_MODULE} in {GO_MODULE} {GO_VERSION})"
)


def focused_complete(suite, stdout):
    if suite not in FOCUSED_SUITES:
        return True
    passed = [match.group(1) for line in stdout.splitlines() if (match := GO_PASS.match(line))]
    return sorted(passed) == sorted(FOCUSED_SUITES[suite][1])


def failed_output(text):
    # A diagnostic can start like a progress notice and end with an error.
    for line in text.splitlines():
        line = line.lstrip(" \t")
        if GO_FAILURE.search(line) or (line.startswith("go:") and not GO_PROGRESS.fullmatch(line)):
            return True
    return False


def report_outcome(report, job, snapshot):
    """Return a terminal outcome only for a complete report from this job."""
    if not isinstance(report, dict) or report.get("job") != job or report.get("snapshot") != snapshot:
        return None
    kind, code = report.get("outcome"), report.get("exit_code")
    if kind in ("setup_failed", "execution_failed") and code is None and isinstance(report.get("error"), str):
        return "cloud_failed"
    if kind != "tests" or type(code) is not int or "error" in report or "truncated_streams" in report:
        return None
    for key in ("test_uid", "test_gid", "cpu_count"):
        if type(report.get(key)) is not int or report[key] <= 0:
            return None
    for key in ("test_seconds", "setup_seconds"):
        seconds = report.get(key)
        if type(seconds) not in (float, int) or seconds < 0 or (type(seconds) is float and not math.isfinite(seconds)):
            return None
    if report.get("temporary_directory_mode") not in ("0750", "0700"):
        return None
    # A provider or a saved report may omit the truncation marker.
    for key in ("stdout", "stderr"):
        stream = report.get(key)
        if not isinstance(stream, str) or len(stream.encode("utf-8")) > MAX_STREAM_BYTES:
            return None
    if code == 0:
        stdout = report["stdout"]
        if failed_output(stdout) or failed_output(report["stderr"]):
            return None
        if snapshot["suite"] == "go-test":
            # GOFLAGS=-count=1 must produce at least one real package result.
            if not any(GO_PACKAGE.match(line) for line in stdout.splitlines()):
                return None
        elif snapshot["suite"] not in FOCUSED_SUITES or not focused_complete(snapshot["suite"], stdout):
            return None
    return "tests_failed" if code else "passed"


def test_identity(temporary, repo, home):
    """Drop privileges only in the test subprocess, never in the Colab kernel."""
    if os.geteuid() != 0:
        return {}
    try:
        account = pwd.getpwnam("nobody")
    except KeyError as exc:
        raise ValueError("missing unprivileged test account") from exc
    uid, gid = account.pw_uid, account.pw_gid
    if uid <= 0 or gid <= 0:
        raise ValueError("invalid unprivileged test account")
    # Go reads the public sources and toolchain. Make writes its caches inside the repo.
    cache = repo / ".cache"
    cache.mkdir(mode=0o700, exist_ok=True)
    os.chown(temporary, -1, gid)
    # Root.OpenRoot opens each ancestor of CLI inputs for reading.
    temporary.chmod(0o750)
    for path in (home, cache):
        os.chown(path, uid, gid)
    return {"user": uid, "group": gid, "extra_groups": []}


def sha256(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def unpack(archive, destination):
    with tarfile.open(archive, "r:*") as bundle:
        bundle.extractall(destination, filter="data")


def install_go(repo, destination, deadline):
    go_mod = (repo / "go.mod").read_text(encoding="utf-8")
    match = re.search(r"^go (1\.[0-9]+\.[0-9]+)$", go_mod, re.MULTILINE)
    if match is None or os.uname().machine != "x86_64" or not shutil.which("cc"):
        raise ValueError("unsupported Go toolchain or CPU image")
    version = "go" + match[1]
    with urlopen("https://go.dev/dl/?mode=json&include=all", timeout=max(1, deadline - time.monotonic())) as stream:
        releases = json.load(stream)
    filename = version + ".linux-amd64.tar.gz"
    entry = next(file for release in releases if release["version"] == version
                 for file in release["files"] if file["filename"] == filename)
    archive = destination / filename
    with urlopen("https://go.dev/dl/" + filename, timeout=max(1, deadline - time.monotonic())) as source:
        with archive.open("wb") as target:
            shutil.copyfileobj(source, target)
    if sha256(archive) != entry["sha256"]:
        raise ValueError("Go toolchain checksum mismatch")
    unpack(archive, destination)
    return destination / "go/bin/go"


def tail(path, truncated):
    with path.open("rb") as stream:
        size = path.stat().st_size
        if size > MAX_STREAM_BYTES:
            truncated.append(path.name)
            stream.seek(size - MAX_STREAM_BYTES)
        return stream.read().decode("utf-8", errors="replace")


def execute(request, source=None, output=None):
    start = time.monotonic()
    deadline = start + request["seconds"]
    manifest = request["snapshot"]
    job_name = request["name"]
    report = {"job": request["job"], "snapshot": manifest, "outcome": "setup_failed", "exit_code": None,
              "cpu_count": os.cpu_count()}
    output = output or Path("/") / (job_name + "-report.json")
    try:
        with tempfile.TemporaryDirectory() as directory:
            temporary = Path(directory)
            archive = source or temporary / "source.tar"
            if source is None:
                with archive.open("wb") as assembled:
                    for filename in request["chunks"]:
                        chunk = next((base / filename for base in (Path("/"), Path.cwd(), Path("/content"))
                                      if (base / filename).is_file()))
                        with chunk.open("rb") as stream:
                            shutil.copyfileobj(stream, assembled)
            if sha256(archive) != manifest["sha256"]:
                raise ValueError("source snapshot checksum mismatch")
            unpack(archive, temporary)
            repo = temporary / "prifly"
            go = install_go(repo, temporary, deadline)
            home = temporary / "home"
            home.mkdir(mode=0o700)
            identity = test_identity(temporary, repo, home)
            report["temporary_directory_mode"] = format(temporary.stat().st_mode & 0o777, "04o")
            env = {"PATH": "/usr/bin:/bin", "LANG": "C.UTF-8", "GOTOOLCHAIN": "local",
                   "GOTELEMETRY": "off", "HOME": str(home), "GOPATH": str(home / "gopath"),
                   "GOCACHE": str(home / "go-cache"), "GOMODCACHE": str(home / "go-mod"),
                   "TMPDIR": str(home), "GOFLAGS": "-count=1"}
            suite = manifest["suite"]
            if suite == "go-test":
                command = ["make", "test", "GO=" + str(go)]
            elif suite in FOCUSED_SUITES:
                package, expected = FOCUSED_SUITES[suite]
                pattern = "^(" + "|".join(expected) + ")$"
                command = ["python3", "-B", "test/e2e/go_test_environment.py", str(go), "test", "-count=1",
                           "-v", "-timeout", "2m", "-run", pattern, package]
            else:
                raise ValueError("unapproved Go suite")
            began_tests = time.monotonic()
            report["setup_seconds"] = round(began_tests - start, 3)
            stdout, stderr = temporary / "stdout", temporary / "stderr"
            with stdout.open("wb") as out, stderr.open("wb") as err:
                completed = subprocess.run(command, cwd=repo, env=env, stdout=out, stderr=err,
                                           timeout=max(1, deadline - began_tests), check=False, **identity)
            report["test_seconds"] = round(time.monotonic() - began_tests, 3)
            report["test_uid"] = identity.get("user", os.geteuid())
            report["test_gid"] = identity.get("group", os.getegid())
            truncated = []
            report["stdout"], report["stderr"] = tail(stdout, truncated), tail(stderr, truncated)
            if truncated:
                # Keep bounded diagnostics, but never certify a partial log.
                report.update(outcome="execution_failed", error="output_truncated",
                              truncated_streams=truncated, process_exit_code=completed.returncode)
            elif completed.returncode == 0 and not focused_complete(suite, report["stdout"]):
                raise ValueError("incomplete focused test run")
            else:
                report.update(outcome="tests", exit_code=completed.returncode)
    except (OSError, ValueError, StopIteration, tarfile.TarError, subprocess.SubprocessError) as exc:
        report["error"] = type(exc).__name__
        if "setup_seconds" in report:
            report["outcome"] = "execution_failed"
    temporary_output = output.with_suffix(".tmp")
    temporary_output.write_text(json.dumps(report, ensure_ascii=False), encoding="utf-8")
    temporary_output.replace(output)
    return report


if "REQUEST" in globals():
    execute(REQUEST)
