#!/usr/bin/env python3
"""Run the tests an edit can affect, for use while developing.

A package whose Go files changed runs with every package that imports it,
directly or not. Some tests open files by path instead of importing them --
schemas, examples, the glossary -- and choosing by name misses exactly those,
so a changed file outside a package is mapped to the packages whose tests read
it. A change the map cannot reason about (build files, CI, go.mod) runs all.

This is the everyday check. It never replaces the full gate before a commit is
released: `make ci-check`, then `make qualify`.
"""

import argparse
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import subprocess
import sys
from urllib.parse import unquote, urlsplit

MODULE = "github.com/stenhigh/prifly"

# First matching path or directory prefix -> tests that read those files.
READ_BY_PATH = {
    "SECURITY.md": ["./internal/release"],
    "schemas/": ["./internal/runtime", "./internal/flow", "./cmd/prifly"],
    "examples/operations/": ["./cmd/prifly"],
    "examples/": ["./internal/runtime", "./internal/flow", "./cmd/prifly"],
    "test/fixtures/": ["./internal/runtime", "./internal/flow", "./cmd/prifly"],
    "openspec/specs/": ["./internal/runtime"],
}
# A change here decides how everything is built or checked.
RUN_ALL_FILES = {"Makefile", "go.mod", "go.sum"}
RUN_ALL_DIRS = (".github/", "scripts/")
# These OpenSpec files describe a change. Deltas, fixtures and evidence can be test inputs.
CHANGE_DOC = re.compile(r"openspec/changes/[a-z0-9-]+/(proposal|design|tasks)\.md")
MARKDOWN_LINK = re.compile(r"\]\(\s*(?:<([^>]+)>|([^\s()]+))")


def run(*args, env=None):
    return subprocess.run(args, check=True, capture_output=True, text=True, env=env).stdout


def ordinary_doc(name):
    return name == "README.md" or CHANGE_DOC.fullmatch(name) is not None


def full_input(name):
    return name in RUN_ALL_FILES or name.startswith(RUN_ALL_DIRS)


def changes(base, *, committed=False, staged=False):
    if staged:
        diff = ["--cached", "HEAD"]
    elif committed:
        # The checkout is the tested tree. Ignore worktree/index state in CI.
        base = run("git", "rev-parse", "--verify", "--end-of-options", base + "^{commit}").strip()
        if subprocess.run(["git", "merge-base", "--is-ancestor", base, "HEAD"]).returncode:
            raise ValueError("the CI comparison base is not an ancestor of the tested commit")
        diff = [base, "HEAD"]
    else:
        diff = [run("git", "merge-base", "--", base, "HEAD").strip()]
    data = subprocess.check_output(["git", "diff", "--name-status", "--no-renames", "-z", *diff, "--"])
    fields = os.fsdecode(data).split("\0")[:-1]
    statuses = {name: status for status, name in zip(fields[::2], fields[1::2], strict=True)}
    if not committed and not staged:
        added = subprocess.check_output(["git", "ls-files", "--others", "--exclude-standard", "-z"])
        statuses.update((name, "A") for name in os.fsdecode(added).split("\0") if name)
    return statuses, diff


def doc_paths(statuses):
    return {
        name for name, status in statuses.items()
        if status in {"A", "M"} and ordinary_doc(name)
        and Path(name).is_file() and not Path(name).is_symlink()
        and not Path(name).stat().st_mode & 0o111
    }


def check_docs(paths):
    root = Path.cwd()
    for name in sorted(paths):
        print(f"test-changed: documentation {name}", flush=True)
        doc = Path(name)
        text = doc.read_text(encoding="utf-8")
        if "\0" in text:
            raise ValueError(f"{name}: expected a text document")
        fence = ""
        for number, line in enumerate(text.splitlines(), 1):
            marker = re.match(r"^ {0,3}(`{3,}|~{3,})(.*)$", line)
            if marker and not fence:
                fence = marker[1]
                continue
            if marker and marker[1].startswith(fence) and fence and not marker[2].strip():
                fence = ""
                continue
            if fence:
                continue
            prose = re.sub(r"`+[^`]+`+", "", line)
            for match in MARKDOWN_LINK.finditer(prose):
                target = urlsplit(match[1] or match[2])
                if target.scheme or target.netloc or not target.path or target.path.startswith("/"):
                    continue
                destination = (doc.parent / unquote(target.path)).resolve()
                if not destination.is_relative_to(root) or not destination.exists():
                    raise ValueError(f"{name}:{number}: missing local link target {target.path!r}")
        if fence:
            raise ValueError(f"{name}: unclosed Markdown code fence")


def packages(go="go"):
    """Include consumers from the native and both published platform graphs."""
    graphs = [None, ("linux", "amd64"), ("darwin", "arm64")]
    decoder, result = json.JSONDecoder(), {}
    for platform in graphs:
        env = None if platform is None else dict(os.environ, GOOS=platform[0], GOARCH=platform[1], CGO_ENABLED="0")
        out = run(go, "list", "-json", "./...", env=env)
        index = 0
        while index < len(out):
            index += len(out[index:]) - len(out[index:].lstrip())
            if index >= len(out):
                break
            pkg, index = decoder.raw_decode(out, index)
            info = result.setdefault(pkg["ImportPath"], {"dir": pkg["Dir"], "imports": set(), "embeds": set()})
            for field in ("Imports", "TestImports", "XTestImports"):
                info["imports"].update(pkg.get(field, []))
            for field in ("EmbedFiles", "TestEmbedFiles", "XTestEmbedFiles"):
                info["embeds"].update(pkg.get(field, []))
    return result


def choose(files, graph, root, report=lambda *_: None):
    """The go test command and extra steps for these changed files."""
    by_dir = {info["dir"][len(root) + 1:]: path for path, info in graph.items()}
    embed_owners = {}
    for path, info in graph.items():
        for name in info.get("embeds", ()):
            relative = os.path.relpath(os.path.join(info["dir"], name), root)
            embed_owners.setdefault(relative, set()).add(path)
    selected, reasons, extra, everything = set(), {}, [], None

    ui_suites = set()
    for name in files:
        if full_input(name):
            everything = name
            continue
        owners = embed_owners.get(name, ())
        for owner in owners:
            selected.add(owner)
            reasons.setdefault(owner, name)
        matched = bool(owners)
        for prefix, targets in READ_BY_PATH.items():
            if name == prefix or (prefix.endswith("/") and name.startswith(prefix)):
                matched = True
                for target in targets:
                    path = MODULE + target[1:]
                    selected.add(path)
                    reasons.setdefault(path, name)
                if prefix == "schemas/":
                    extra.append(["make", "schemas-check"])
                break
        directory = name.rsplit("/", 1)[0] if "/" in name else ""
        if directory in by_dir:
            selected.add(by_dir[directory])
            reasons.setdefault(by_dir[directory], name)
            if name.endswith("_test.go"):
                selected.add(MODULE + "/internal/testguard")
                reasons.setdefault(MODULE + "/internal/testguard", name)
            if not name.endswith(".go"):
                for family in ("monitor", "light"):
                    if name.startswith(f"cmd/prifly/{family}"):
                        ui_suites.add(family)
                if name == "cmd/prifly/monitor-theme.js":
                    ui_suites.add("light")
            continue
        if not matched:
            everything = everything or name

    if everything:
        ui_suites.update(("monitor", "light"))
        report(f"test-changed: {everything} decides how everything is built or checked -> all packages")
        command = ["go", "test", "./..."]
    else:
        # Everything that imports a selected package, directly or through others.
        closure = set(selected)
        grew = True
        while grew:
            grew = False
            for path, info in graph.items():
                if path not in closure and info["imports"] & closure:
                    closure.add(path)
                    reasons.setdefault(path, "imports " + next(iter(info["imports"] & closure)))
                    grew = True
        for path in sorted(closure):
            report(f"  {path[len(MODULE) + 1:] or '.'}  <- {reasons.get(path, '')}")
        if not closure and not extra:
            report("test-changed: the changes are read by no test")
            return None, []
        command = ["go", "test"] + ["./" + path[len(MODULE) + 1:] for path in sorted(closure)] if closure else []

    extra.extend(["node", f"cmd/prifly/{family}_ui_test.cjs"] for family in sorted(ui_suites))
    return command, extra


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--base", default="origin/main")
    parser.add_argument("--go", default="go")
    parser.add_argument("--timeout", default="20m", help="Go test timeout per package")
    snapshots = parser.add_mutually_exclusive_group()
    snapshots.add_argument("--committed", action="store_true", help="compare the committed CI tree with its base")
    snapshots.add_argument("--staged", action="store_true", help="select staged changes after the commit gate checks their bytes")
    parser.add_argument("--ci-route", choices=("pr", "main"), help="print the CI route without loading Go")
    parser.add_argument("--verify", action="store_true", help="add lint checks and run full ci-check on unknown inputs")
    parser.add_argument("--dry-run", action="store_true", help="print the selection without running it")
    args = parser.parse_args()

    if args.ci_route and not args.committed:
        parser.error("--ci-route requires --committed")
    root = run("git", "rev-parse", "--show-toplevel").strip()
    os.chdir(root)
    try:
        statuses, diff = changes(args.base, committed=args.committed, staged=args.staged)
    except (subprocess.CalledProcessError, ValueError) as error:
        if args.ci_route:
            print(f"test-changed: cannot compare CI snapshots; full verification required ({error})", file=sys.stderr)
            print("full")
            return 0
        raise
    docs = doc_paths(statuses)
    files = sorted(statuses.keys() - docs)
    full = any(full_input(name) for name in files)
    if args.ci_route:
        if not files:
            print("docs")
        else:
            print("full" if full or args.ci_route == "main" else "affected")
        return 0

    print(f"test-changed: {len(statuses)} changed files", flush=True)
    if not args.dry_run and (args.verify or docs):
        paths = [] if args.verify else sorted(docs)
        subprocess.run(["git", "diff", "--check", *diff, "--", *paths], check=True)
    if docs:
        if args.dry_run:
            print("test-changed: check documentation " + shlex.join(sorted(docs)))
        else:
            check_docs(docs)
    if not files:
        return 0
    go = shutil.which(args.go)
    if not go:
        raise ValueError(f"Go toolchain not found: {args.go!r}")
    go = os.path.abspath(go)
    command, extra = choose(files, {} if full else packages(go), root, report=print)
    env = dict(os.environ, PATH=os.pathsep.join((str(Path(go).parent), os.environ.get("PATH", os.defpath))))
    if args.verify and command == ["go", "test", "./..."]:
        steps = [["make", "ci-check"]]
    else:
        steps = ([command] if command else []) + extra
        if args.verify:
            steps.append(["make", "fmt-check", "refusal-check"])

    seen = set()
    for step in steps:
        key = tuple(step)
        if key in seen:
            continue
        seen.add(key)
        if step[0] == "go":
            step = [go, "test", "-timeout", args.timeout, *step[2:]]
        if step[0] == "make":
            step = [*step, "GO=" + go]
        print("test-changed: " + shlex.join(step), flush=True)
        if not args.dry_run:
            code = subprocess.run(step, env=env).returncode
            if code:
                return code
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (OSError, subprocess.CalledProcessError, ValueError) as error:
        detail = getattr(error, "stderr", None)
        print(f"test-changed: {detail.strip() if detail else error}", file=sys.stderr)
        sys.exit(1)
