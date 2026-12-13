"""Prepare or verify the public source snapshot used by the Colab pilot."""

import argparse
import hashlib
import json
import math
import os
from pathlib import Path, PurePosixPath
import re
import stat
import subprocess
import tarfile
import tempfile

REPOSITORY = "https://github.com/StenHigh/prifly.git"
SUITES = ("go-smoke", "go-test", "go-permissions", "go-cli-permissions")
MAX_ARCHIVE_BYTES = 128 * 1024 * 1024


def strict_json(raw, *, lower_keys=True):
    """Decode one unambiguous UTF-8 value, including nested reports and samples."""
    def unique_object(pairs):
        obj = {}
        for key, value in pairs:
            if lower_keys and (not key.isascii() or key != key.lower()):
                raise ValueError("pilot JSON keys must be lower-case ASCII")
            if key in obj:
                raise ValueError("duplicate JSON key")
            obj[key] = value
        return obj

    def check(value, depth=0):
        nonlocal nodes
        nodes += 1
        if depth > 64 or nodes > 100_000:
            raise ValueError("JSON exceeds the pilot limits")
        if isinstance(value, dict):
            for key, child in value.items():
                key.encode("utf-8")
                check(child, depth + 1)
        elif isinstance(value, list):
            for child in value:
                check(child, depth + 1)
        elif isinstance(value, str):
            value.encode("utf-8")  # Reject unpaired escaped surrogates.
        elif type(value) in (int, float) and (abs(value) > 2**53 - 1 or not math.isfinite(value)):
            raise ValueError("invalid JSON number")

    nodes = 0
    if isinstance(raw, bytes):
        raw = raw.decode("utf-8")
    try:
        value = json.loads(raw, object_pairs_hook=unique_object)
    except RecursionError as exc:
        raise ValueError("JSON exceeds the pilot depth limit") from exc
    check(value)
    return value


def save(path, value):
    fd, temporary = tempfile.mkstemp(dir=path.parent)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as stream:
            json.dump(value, stream, separators=(",", ":"), allow_nan=False)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
        fd = os.open(path.parent, os.O_RDONLY)
        try:
            os.fsync(fd)
        finally:
            os.close(fd)
    finally:
        Path(temporary).unlink(missing_ok=True)


def identity(run, activation, manifest):
    values = [run, activation, manifest["suite"], manifest["revision"], manifest["sha256"]]
    return hashlib.sha256(json.dumps(values, separators=(",", ":")).encode()).hexdigest()


def confirmed_no_dispatch(record, job):
    """Only a definite zero-effect refusal can release a route for another provider."""
    # Only the idle baseline can precede allocation. Every later sample
    # comes from cost monitoring or cleanup, even if billing rounded to zero.
    samples = record.get("samples", [])
    if not isinstance(samples, list) or len(samples) > 1:
        return False
    if samples:
        sample = samples[0]
        if (not isinstance(sample, dict)
                or any(type(sample.get(k)) is not int for k in ("balance", "rate", "assignments"))
                or sample["balance"] <= 0 or sample["rate"] != 0 or sample["assignments"] != 0):
            return False
    return (record.get("job") == job and record.get("phase") == "stopped"
            and record.get("outcome") in ("provider_declined", "input_rejected")
            and type(record.get("reservation")) is int and record["reservation"] == 0
            and record.get("endpoint") is None and record.get("report") is None
            and not any(key in record for key in ("exec_exit_code", "stop_requested", "measured_milliunits")))


def verify_archive(archive, digest):
    """The upload must contain only regular source files and directories."""
    with archive.open("rb") as stream:
        size = os.fstat(stream.fileno()).st_size
        if not 0 < size <= MAX_ARCHIVE_BYTES:
            raise ValueError("source snapshot size is outside the pilot limit")
        if hashlib.file_digest(stream, "sha256").hexdigest() != digest:
            raise ValueError("source snapshot SHA-256 does not match")
        stream.seek(0)
        with tarfile.open(fileobj=stream, mode="r:") as bundle:
            for member in bundle:
                name = PurePosixPath(member.name)
                if (
                    not name.parts
                    or name.parts[0] != "prifly"
                    or any(part in {"..", ".git", ".env", "local.yaml"} for part in name.parts)
                    or not (member.isdir() or member.isfile())
                ):
                    raise ValueError("source snapshot contains an unapproved member")
            if bundle.getmember("prifly/go.mod").type != tarfile.REGTYPE:
                raise ValueError("source snapshot is missing a regular go.mod")


def freeze_archive(source, destination, digest):
    """Verify a private copy so transfer and the checksum use the same bytes."""
    fd = os.open(source, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as stream, destination.open("xb") as fixed:
        info = os.fstat(stream.fileno())
        if not stat.S_ISREG(info.st_mode) or not 0 < info.st_size <= MAX_ARCHIVE_BYTES:
            raise ValueError("source snapshot must be a bounded regular archive")
        remaining = MAX_ARCHIVE_BYTES + 1
        while remaining and (chunk := stream.read(min(remaining, 1024 * 1024))):
            fixed.write(chunk)
            remaining -= len(chunk)
    verify_archive(destination, digest)


def prepare(revision, suite, directory):
    if not re.fullmatch(r"[0-9a-f]{40}", revision) or suite not in SUITES:
        raise ValueError("choose a full public commit and a supported Go suite")
    directory.mkdir(mode=0o700, parents=True, exist_ok=True)
    env = {
        "PATH": os.defpath,
        "LANG": "C",
        "GIT_CONFIG_NOSYSTEM": "1",
        "GIT_CONFIG_GLOBAL": os.devnull,
        "GIT_TERMINAL_PROMPT": "0",
    }

    def git(repo, *args, **kwargs):
        return subprocess.run(
            ["git", "-C", str(repo), "-c", "credential.helper=", *args],
            env=env, stdin=subprocess.DEVNULL, stderr=subprocess.PIPE,
            check=True, timeout=120, **kwargs,
        )

    archive = directory / "source.tar"
    manifest = directory / "source.json"
    if archive.exists() or manifest.exists():
        raise FileExistsError("choose a new directory for the source snapshot")
    with tempfile.TemporaryDirectory(dir=directory) as temporary:
        isolated = Path(temporary)
        git(isolated, "init", "--bare", "--quiet")
        git(isolated, "fetch", "--quiet", "--no-tags", "--depth=1", REPOSITORY, revision)
        commit = git(isolated, "rev-parse", "--verify", "FETCH_HEAD^{commit}", stdout=subprocess.PIPE)
        if commit.stdout.decode().strip() != revision:
            raise ValueError("GitHub did not return the requested commit")
        temp_archive = isolated / "snapshot.tar"
        with temp_archive.open("xb") as stream:
            git(isolated, "archive", "--format=tar", "--prefix=prifly/", revision, stdout=stream)
        with temp_archive.open("rb") as stream:
            digest = hashlib.file_digest(stream, "sha256").hexdigest()
        verify_archive(temp_archive, digest)
        receipt = {"revision": revision, "sha256": digest, "suite": suite}
        temp_manifest = isolated / "source.json"
        temp_manifest.write_text(json.dumps(receipt) + "\n", encoding="utf-8")
        os.link(temp_archive, archive)
        os.link(temp_manifest, manifest)
    return receipt


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("revision")
    parser.add_argument("suite", choices=SUITES)
    parser.add_argument("directory", type=Path)
    args = parser.parse_args()
    print(json.dumps(prepare(args.revision, args.suite, args.directory)))
