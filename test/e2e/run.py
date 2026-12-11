"""Run the native end-to-end suite with disposable reports and CLI configuration."""
import argparse
from collections import Counter
from pathlib import Path
import subprocess
import sys

from fixture_environment import cli_environment, leased_session


GROUPS = {
    "core": ("install", "examples", "fixture-environment", "authoring", "cli", "core", "context",
             "parallel-worktrees", "monitor", "capacity", "decision-choice", "bind-run", "epic-parallelism", "installation-reset", "progress"),
    "extension-points": ("extension-points",),
    "workflow-composition": ("workflow-composition",),
    "unified": ("unified-composition", "unified-groups"),
}


def main(binary, group=None):
    here = Path(__file__).resolve().parent
    root, lease = leased_session()
    env = cli_environment()

    def python(script, *args):
        return [sys.executable, "-B", here / script, *args]

    def cli(name, *args):
        return python(f"verify-{name}.py", "--binary", binary, *args)

    commands = {
        "install": ["sh", here / "verify-install.sh"],
        "examples": python("test_examples.py"),
        "fixture-environment": python("test_fixture_environment.py", "--binary", binary),
        "decision-choice": cli("decision-choice", "--target", root / "decision-choice"),
        "bind-run": python(here.parents[1] / "examples/workflows/epic-merge-request/bind_run.py", binary),
        "installation-reset": python("fixture_environment.py", sys.executable, "-B",
                                     here / "verify-installation-reset.py", binary),
        "progress": cli("progress", "--target", root / "progress"),
    }
    for name in ("authoring", "cli", "core", "context", "parallel-worktrees", "monitor", "capacity", "epic-parallelism"):
        commands[name] = cli(name)
    for name, flag in (("extension-points", "--output"), ("workflow-composition", "--report"),
                       ("unified-composition", "--output"), ("unified-groups", "--output")):
        commands[name] = cli(name, flag, root / f"{name}-results.json")

    scheduled = Counter(name for cases in GROUPS.values() for name in cases)
    expected = Counter(commands.keys())
    if scheduled != expected:
        raise SystemExit(f"e2e groups must cover each case once. Missing: {expected - scheduled}. Extra: {scheduled - expected}.")
    for selected in (GROUPS if group is None else (group,)):
        print(f"e2e {selected}: {len(GROUPS[selected])} scenarios of {len(expected)}", flush=True)
        for name in GROUPS[selected]:
            case_env = {**env, "TMPDIR": str(root)} if name == "install" else env
            subprocess.run(commands[name], check=True, env=case_env, pass_fds=(lease,))
            if name == "progress":
                assert (root / "progress").is_dir(), "--target must retain the explicitly requested fixture"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("--group", choices=GROUPS)
    args = parser.parse_args()
    main(args.binary.resolve(strict=True), args.group)
