"""Seal the two Git trees and their committed patch for a single Classic review."""

import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile


MAX_ARTIFACT_BYTES = 16 << 20  # Core's artifact limit. Larger patches remain readable by tree ID.


def encode(value):
    return json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode("utf-8")


def write_committed_patch(objects, target, patch):
    # With an empty worktree Git reads .gitattributes from the target index.
    # A private Git directory also excludes the current repository's info/attributes.
    env = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
    env.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull, GIT_ATTR_NOSYSTEM="1")
    with tempfile.TemporaryDirectory(prefix="classic-review-git-") as scratch:
        subprocess.run(["git", "init", "-q", "--template=", scratch], env=env, check=True)
        git = ["git", "--no-replace-objects", "-C", scratch, "-c", "core.attributesFile=" + os.devnull]
        env["GIT_OBJECT_DIRECTORY"] = objects
        subprocess.run([*git, "read-tree", target["head_tree"]], env=env, check=True)
        subprocess.run([*git, "diff-tree", "--no-commit-id", "-r", "-p", "--binary", "--full-index",
                        "--no-ext-diff", "--no-textconv", "--no-renames", "--no-color", "--no-relative",
                        "--ignore-submodules=none", target["base_tree"], target["head_tree"], "--"],
                       env=env, stdout=patch, check=True)


def capture(repository, implementation):
    git = ["git", "--no-replace-objects", "-C", repository]
    target = {}
    for side in ("base", "head"):
        commit = implementation[f"{side}_commit"]
        if not re.fullmatch(r"[0-9a-f]{40}", commit):
            raise ValueError(f"Expected a full {side} commit ID")
        if subprocess.check_output([*git, "cat-file", "-t", commit]).strip() != b"commit":
            raise ValueError(f"{commit} is not a commit")
        target[f"{side}_commit"] = commit
        target[f"{side}_tree"] = subprocess.check_output([*git, "rev-parse", commit + "^{tree}"]).decode().strip()
    objects = subprocess.check_output([*git, "rev-parse", "--path-format=absolute", "--git-path", "objects"])
    with tempfile.TemporaryFile() as patch:
        write_committed_patch(os.fsdecode(objects).rstrip("\n"), target, patch)
        if patch.tell() <= MAX_ARTIFACT_BYTES:
            patch.seek(0)
            try:
                target["patch"] = patch.read().decode("utf-8")
            except UnicodeDecodeError:
                pass  # The reviewer reads the named Git objects for non-UTF-8 files.
            if len(encode(target)) > MAX_ARTIFACT_BYTES:
                target.pop("patch", None)
    return target


def main():
    envelope = json.load(sys.stdin)
    context = json.loads(Path(os.environ["PRIFLY_CONTEXT_FILE"]).read_bytes())
    result = {"schema_version": "1", **{k: envelope[k] for k in ("run_id", "step_instance_id", "attempt_id")},
              "envelope_digest": os.environ["PRIFLY_ENVELOPE_DIGEST"], "outputs": {},
              "evidence_refs": [], "effect_receipt_refs": []}
    try:
        implementation = json.loads(Path(context["inputs"]["implementation"]["path"]).read_bytes())
        raw = encode(capture(os.environ["PRIFLY_REPOSITORY_WORKSPACE"], implementation))
        slot = context["outputs"]["candidate"]
        Path(slot["path"]).write_bytes(raw)
        result["outputs"]["candidate"] = {key: slot[key] for key in ("artifact_id", "revision")}
        result["outputs"]["candidate"]["digest"] = "sha256:" + hashlib.sha256(raw).hexdigest()
        result.update(verdict="pass", summary="Captured the recorded base and repaired commit from Git objects.")
    except (OSError, KeyError, ValueError, subprocess.SubprocessError) as error:
        result.update(verdict="fail", summary=f"Could not capture the recorded Git commits: {error}")
    os.write(3, encode(result) + b"\n")


if __name__ == "__main__":
    main()
