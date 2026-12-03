"""Run the native end-to-end suite with disposable reports and CLI configuration."""
from pathlib import Path
import subprocess
import sys

from fixture_environment import cli_environment, leased_session


def main(binary):
    here = Path(__file__).resolve().parent
    root, lease = leased_session()
    env = cli_environment()

    def run(script, *arguments):
        subprocess.run([sys.executable, "-B", here / script, *arguments], check=True, env=env,
                       pass_fds=(lease,))

    subprocess.run(["sh", here / "verify-install.sh"], check=True, env={**env, "TMPDIR": str(root)},
                   pass_fds=(lease,))
    run("test_examples.py")
    run("test_fixture_environment.py", "--binary", binary)
    for name in ("authoring", "cli", "core", "context", "parallel-worktrees", "monitor", "capacity"):
        run(f"verify-{name}.py", "--binary", binary)
    run("verify-decision-choice.py", "--binary", binary, "--target", root / "decision-choice")
    run(here.parents[1] / "examples/workflows/epic-merge-request/bind_run.py", binary)
    target = root / "progress"
    run("verify-progress.py", "--binary", binary, "--target", target)
    assert target.is_dir(), "--target must retain the explicitly requested fixture"
    for name, flag in (("extension-points", "--output"), ("workflow-composition", "--report"),
                       ("unified-composition", "--output"), ("unified-groups", "--output")):
        run(f"verify-{name}.py", "--binary", binary, flag, root / f"{name}-results.json")


if __name__ == "__main__":
    main(Path(sys.argv[1]).resolve(strict=True))
