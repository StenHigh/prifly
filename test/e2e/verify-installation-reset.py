#!/usr/bin/env python3
"""Exercise user-wide reset with a disposable home and real Git worktrees."""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys


def cli(binary, *arguments, error=None):
    proc = subprocess.run([binary, "--json", *arguments], capture_output=True, text=True, timeout=60)
    if error is None:
        assert proc.returncode == 0, proc.stderr
    else:
        assert proc.returncode != 0, proc.stdout
        assert json.loads(proc.stderr.splitlines()[-1])["code"] == error, proc.stderr
    return json.loads(proc.stdout) if proc.stdout else None


def git(root, *arguments):
    return subprocess.check_output(["git", "-C", root, *arguments], text=True, timeout=15).strip()


def main(binary):
    root = Path.cwd().resolve()
    # Always use a newly created home. Even a direct invocation outside
    # fixture_environment must never discover a developer's Authorities.
    home = root / "reset-test-home"
    home.mkdir(mode=0o700)
    os.environ["HOME"] = str(home)
    os.environ["XDG_CONFIG_HOME"] = str(home / ".config")

    source = root / "source"
    source.mkdir()
    git(source, "init", "-q", "--initial-branch=main")
    git(source, "config", "user.name", "Reset fixture")
    git(source, "config", "user.email", "reset@example.invalid")
    (source / ".gitignore").write_text("ignored.txt\n")
    (source / "file.txt").write_text("source bytes\n")
    git(source, "add", ".gitignore", "file.txt")
    git(source, "commit", "-qm", "base")

    standalone = root / "standalone"
    external = root / "external"
    project = cli(binary, "project", "init", "--repository", str(source))
    authority = Path(project["authority_root"])
    old_local = (source / ".prifly/local.yaml").read_bytes()
    cli(binary, "init", str(standalone))
    cli(binary, "init", str(external))
    configured = standalone / "prifly.json"
    author_bytes = configured.read_bytes() + b"\n"
    configured.write_bytes(author_bytes)
    installation = ".prifly/installation.json"
    old_id = json.loads((authority / installation).read_bytes())["id"]

    # Exercise discovery from the former registry and explicit roots.
    old_config = (home / "Library/Application Support" if sys.platform == "darwin"
                  else Path(os.environ["XDG_CONFIG_HOME"]))
    current = home / ".prifly/monitor/sources"
    old_registry = old_config / "Pri-Fly/monitor/sources"
    old_registry.mkdir(parents=True, exist_ok=True)
    for path in (standalone, authority):
        name = hashlib.sha256(os.fsencode(path)).hexdigest()
        (old_registry / name).write_text(str(path))
    name = hashlib.sha256(os.fsencode(external)).hexdigest()
    (current / name).unlink()

    claim = cli(binary, "--project", str(authority), "claim", "create", "--repository",
                str(source), "--owner", "session:reset-fixture")["claim"]
    worktree = authority / claim["path"]
    (worktree / "unpublished.txt").write_text("local commit\n")
    git(worktree, "add", "unpublished.txt")
    git(worktree, "commit", "-qm", "local")
    head = git(worktree, "rev-parse", "HEAD")
    git(worktree, "update-index", "--assume-unchanged", "file.txt")
    (worktree / "file.txt").write_text("masked edit A\n")
    (worktree / "ignored.txt").write_text("ignored file\n")

    user_copy = root / "user-worktree"
    git(source, "worktree", "add", "-qb", "user-worktree", str(user_copy), "main")
    (user_copy / "file.txt").write_text("user worktree bytes\n")
    refs = git(source, "show-ref")
    ledger = source / ".git/prifly-claim-ownership.json"
    ledger_body = ledger.read_bytes()
    ledger.unlink()
    flags = ("reset", "--full-force", "--scan-root", str(external))
    blocked = cli(binary, *flags)
    assert blocked["status"] == "blocked" and not blocked.get("digest"), blocked
    ledger.write_bytes(ledger_body)

    inaccessible = root / "missing-authority"
    missing_record = old_registry / hashlib.sha256(os.fsencode(inaccessible)).hexdigest()
    missing_record.write_text(str(inaccessible))
    incomplete = cli(binary, *flags)
    assert incomplete["status"] == "blocked" and not incomplete.get("digest")
    assert any(blocker["path"] == str(inaccessible) for blocker in incomplete["blockers"])
    missing_record.unlink()

    moved = root / "temporarily-moved"
    worktree.rename(moved)
    worktree.symlink_to(user_copy, target_is_directory=True)
    substituted = cli(binary, *flags)
    assert substituted["status"] == "blocked" and not substituted.get("digest")
    worktree.unlink()
    moved.rename(worktree)

    managed_before = sorted(path.relative_to(authority) for path in authority.rglob("*"))
    before = cli(binary, *flags)
    assert len(before["authorities"]) == 3 and not before["blockers"], before
    assert before == cli(binary, *flags), "preview was not deterministic"
    assert sorted(path.relative_to(authority) for path in authority.rglob("*")) == managed_before
    (item,) = [obj for obj in before["objects"] if obj["kind"] == "worktree"]
    assert item["git"]["status"] == "local_work"
    assert head in item["git"]["local_commits"]
    assert any("ignored.txt" in file for file in item["git"]["local_files"])
    assert any("file.txt" in file for file in item["git"]["local_files"])
    assert not (home / ".prifly/.reset-local-installation").exists(), "preview wrote a journal"
    (worktree / "file.txt").write_text("masked edit B\n")
    cli(binary, *flags, "--confirm", before["digest"], error="reset_stale_confirmation")
    assert worktree.is_dir() and (authority / installation).is_file()

    preview = cli(binary, *flags)
    result = cli(binary, *flags, "--confirm", preview["digest"])
    assert result["status"] == "completed" and result["completed"] == len(result["objects"])
    assert not worktree.exists() and str(worktree) not in git(source, "worktree", "list", "--porcelain")
    assert git(source, "show-ref") == refs
    assert (source / "file.txt").read_text() == "source bytes\n"
    assert (user_copy / "file.txt").read_text() == "user worktree bytes\n"
    assert not json.loads(ledger.read_bytes())["claims"]
    assert not list(current.iterdir()) and not list(old_registry.iterdir())
    assert not (home / ".prifly/.reset-local-installation").exists()
    for path in (authority, standalone, external):
        assert not (path / installation).exists() and not (path / ".prifly/state").exists()

    cli(binary, "project", "init", "--repository", str(source))
    cli(binary, "init", str(standalone))
    assert (source / ".prifly/local.yaml").read_bytes() == old_local
    assert configured.read_bytes() == author_bytes
    assert json.loads((authority / installation).read_bytes())["id"] != old_id
    assert cli(binary, "--project", str(authority), "run", "list")["runs"] == []
    print("Full reset verified: three Authorities, dirty worktree, saved Git refs and a fresh init.")


if __name__ == "__main__":
    main(str(Path(sys.argv[1]).resolve(strict=True)))
