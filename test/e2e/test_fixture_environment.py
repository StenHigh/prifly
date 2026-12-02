"""Black-box checks for standalone fixture cleanup and concurrent test sessions."""

import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest


HERE = Path(__file__).resolve().parent
BINARY = None
SESSION = "from fixture_environment import scratch_root; print(scratch_root(), flush=True)"


class FixtureIsolationTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="pf-env-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve()
        home = self.root / "operator"
        self.registry = home / ".prifly/monitor/sources"
        self.registry.mkdir(parents=True)
        (self.registry / ".operator").write_text("keep")
        # A regression may write to this simulated registry, but cannot spawn on the host port.
        (self.registry.parent / "server.log").mkdir()
        self.env = {**os.environ, "HOME": str(home), "XDG_CONFIG_HOME": str(home / ".config"),
                    "TMPDIR": str(self.root)}

    def test_standalone_run(self):
        if BINARY is None:
            self.skipTest("The native end-to-end gate supplies --binary")
        command = [sys.executable, "-B", HERE / "verify-progress.py", "--binary", BINARY]
        with subprocess.Popen(command, env=self.env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True) as child:
            deadline = time.monotonic() + 150
            try:
                while time.monotonic() < deadline:
                    self.assertEqual({p.name for p in self.registry.iterdir()}, {".operator"})
                    try:
                        output, errors = child.communicate(timeout=0.1)
                        break
                    except subprocess.TimeoutExpired:
                        continue
                else:
                    self.fail("Standalone progress check timed out")
            finally:
                if child.poll() is None:
                    child.kill()
                    child.communicate()
        self.assertEqual(child.returncode, 0, errors)
        project = Path(json.loads(output)["root"])
        self.assertFalse(project.exists(), project)
        self.assertEqual({p.name: p.read_text() for p in self.registry.iterdir()}, {".operator": "keep"})

    def test_interrupted_and_concurrent_sessions(self):
        def session(code, **kwargs):
            return subprocess.Popen([sys.executable, "-B", "-c", code], cwd=HERE, env=self.env,
                                    text=True, stdout=subprocess.PIPE, **kwargs)

        with session(SESSION + "; input()", stdin=subprocess.PIPE) as active:
            with session(SESSION + "; input()", stdin=subprocess.PIPE) as interrupted:
                try:
                    live_root = Path(active.stdout.readline().strip())
                    dead_root = Path(interrupted.stdout.readline().strip())
                    self.assertTrue(live_root.is_dir() and dead_root.is_dir())
                    self.assertNotEqual(live_root, dead_root)
                    sentinel = live_root / "active"
                    sentinel.touch()
                    unrelated = live_root.parent / "session-unrelated"
                    unrelated.mkdir()
                    (unrelated / ".lease").symlink_to(sentinel)
                    interrupted.kill()
                    interrupted.wait(timeout=10)
                    with session(SESSION) as next_test:
                        output, _ = next_test.communicate(timeout=10)
                        self.assertEqual(next_test.returncode, 0)
                    self.assertFalse(Path(output.strip()).exists())
                    self.assertFalse(dead_root.exists())
                    self.assertTrue(sentinel.is_file())
                    self.assertTrue(unrelated.is_dir())
                finally:
                    if interrupted.poll() is None:
                        interrupted.kill()
                    active.communicate("\n", timeout=10)
            self.assertEqual(active.returncode, 0)
            self.assertFalse(live_root.exists())

    def test_ad_hoc_script_removes_failed_project_and_preserves_exit_code(self):
        script = """
import json, os, sys, tempfile
from pathlib import Path
project = Path.cwd() / 'fixture'
project.mkdir()
print(json.dumps([str(project), os.environ['HOME'], tempfile.mkdtemp()]))
sys.exit(9)
"""
        result = subprocess.run([sys.executable, "-B", HERE / "fixture_environment.py", sys.executable,
                                 "-c", script], env=self.env, capture_output=True, text=True, timeout=30)
        self.assertEqual(result.returncode, 9, result.stderr)
        for output in json.loads(result.stdout):
            self.assertFalse(Path(output).exists(), output)
        self.assertEqual({p.name for p in self.registry.iterdir()}, {".operator"})

    def test_go_gate_removes_temp_files_after_abrupt_exit(self):
        script = """
import json, os, tempfile
assert os.environ["GOTMPDIR"] == tempfile.gettempdir()
print(json.dumps([os.getcwd(), tempfile.mkdtemp(), tempfile.gettempdir()]), flush=True)
os._exit(17)
"""
        locations = set()
        for _ in range(2):
            result = subprocess.run([sys.executable, "-B", HERE / "go_test_environment.py", sys.executable,
                                     "-c", script], cwd=self.root, env={**self.env, "GOTMPDIR": str(self.root)}, capture_output=True, text=True, timeout=30)
            self.assertEqual(result.returncode, 17, result.stderr)
            checkout, temporary, location = map(Path, json.loads(result.stdout))
            self.assertEqual(checkout, self.root)
            self.assertFalse(temporary.exists())
            locations.add(location)
        self.assertEqual(len(locations), 1, "sequential Go gates must preserve the TMPDIR cache input")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", type=Path, help="also run the native CLI regression")
    selected = parser.parse_args().binary
    if selected:
        BINARY = selected.resolve(strict=True)
    unittest.main(argv=[sys.argv[0]])
