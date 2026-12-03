"""Checks for scripts/test-changed.py: the selection it makes from changed files."""

import importlib.util
import json
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("test_changed", pathlib.Path(__file__).with_name("test-changed.py"))
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
M = module.MODULE
ROOT = "/repo"
GRAPH = {
    M + "/internal/local": {"dir": ROOT + "/internal/local", "imports": set()},
    M + "/internal/flow": {"dir": ROOT + "/internal/flow", "imports": set()},
    M + "/internal/runtime": {"dir": ROOT + "/internal/runtime", "imports": {M + "/internal/local", M + "/internal/flow"}},
    M + "/cmd/prifly": {"dir": ROOT + "/cmd/prifly", "imports": {M + "/internal/runtime"}},
    M + "/internal/testguard": {"dir": ROOT + "/internal/testguard", "imports": set()},
}


def packages(command):
    return sorted(command[2:])


class Selection(unittest.TestCase):
    def test_a_package_runs_with_everything_that_imports_it(self):
        command, _ = module.choose(["internal/local/store.go"], GRAPH, ROOT)
        self.assertEqual(packages(command), ["./cmd/prifly", "./internal/local", "./internal/runtime"])

    def test_a_nested_embedded_file_runs_its_package_and_importers(self):
        graph = {
            **GRAPH,
            M + "/assets": {"dir": ROOT + "/assets", "imports": set(), "embeds": {"readme/logo.jpg"}},
            M + "/cmd/prifly": {
                "dir": ROOT + "/cmd/prifly", "imports": {M + "/internal/runtime", M + "/assets"},
            },
        }
        command, extra = module.choose(["assets/readme/logo.jpg"], graph, ROOT)
        self.assertEqual(command, ["go", "test", "./assets", "./cmd/prifly"])
        self.assertEqual(extra, [])

    def test_a_file_read_by_path_runs_the_tests_that_read_it(self):
        # The author index test opens examples/README.md; it names no Go file.
        command, _ = module.choose(["examples/README.md"], GRAPH, ROOT)
        self.assertIn("./internal/runtime", packages(command))

    def test_composition_and_point_fixtures_run_their_consumers(self):
        for path in ["examples/nested-extension-points/workflow.yaml",
                     "test/fixtures/workflow-composition/consumer/extend.yaml"]:
            with self.subTest(path=path):
                command, _ = module.choose([path], GRAPH, ROOT)
                self.assertEqual(packages(command), ["./cmd/prifly", "./internal/flow", "./internal/runtime"])

    def test_a_changed_test_runs_the_parallel_guard(self):
        command, _ = module.choose(["internal/flow/flow_test.go"], GRAPH, ROOT)
        self.assertIn("./internal/testguard", packages(command))

    def test_a_schema_runs_the_schema_check(self):
        _, extra = module.choose(["schemas/core/questions.schema.json"], GRAPH, ROOT)
        self.assertIn(["make", "schemas-check"], extra)

    def test_the_monitor_page_runs_its_node_test(self):
        _, extra = module.choose(["cmd/prifly/monitor.js"], GRAPH, ROOT)
        self.assertIn(["node", "cmd/prifly/monitor_ui_test.cjs"], extra)

    def test_light_page_runs_its_node_test(self):
        _, extra = module.choose(["cmd/prifly/light.css"], GRAPH, ROOT)
        self.assertEqual(extra, [["node", "cmd/prifly/light_ui_test.cjs"]])

    def test_shared_theme_runs_both_suites(self):
        _, extra = module.choose(["cmd/prifly/monitor-theme.js"], GRAPH, ROOT)
        self.assertEqual(extra, [["node", "cmd/prifly/light_ui_test.cjs"], ["node", "cmd/prifly/monitor_ui_test.cjs"]])

    def test_fallback_runs_everything(self):
        for path in ("Makefile", "somewhere/new.txt"):
            with self.subTest(path=path):
                command, extra = module.choose([path], GRAPH, ROOT)
                self.assertEqual(command, ["go", "test", "./..."])
                self.assertEqual(extra, [["node", "cmd/prifly/light_ui_test.cjs"], ["node", "cmd/prifly/monitor_ui_test.cjs"]])

    def test_planning_documents_are_only_plain_at_known_paths(self):
        self.assertTrue(module.ordinary_doc("README.md"))
        self.assertTrue(module.ordinary_doc("openspec/changes/x/tasks.md"))
        for path in ("examples/README.md", "openspec/specs/x/spec.md", "openspec/changes/x/specs/x/spec.md",
                     "openspec/changes/archive/x/tasks.md", "openspec/changes/x/release-evidence.md",
                     "docs/runtime.go", "README.md.sh", "SECURITY.md", "AGENTS.md"):
            self.assertFalse(module.ordinary_doc(path), path)

    def test_embedded_document_also_runs_consumers_that_read_it_by_path(self):
        graph = {
            **GRAPH,
            M + "/examples": {"dir": ROOT + "/examples", "imports": set(), "embeds": {"README.md"}},
        }
        command, _ = module.choose(["examples/README.md"], graph, ROOT)
        self.assertEqual(packages(command), ["./cmd/prifly", "./examples", "./internal/flow", "./internal/runtime"])

    def test_operations_handbook_runs_the_cli_consumers_only(self):
        graph = {
            **GRAPH,
            M + "/examples": {"dir": ROOT + "/examples", "imports": set(), "embeds": {"operations/commands.md"}},
        }
        command, _ = module.choose(["examples/operations/commands.md"], graph, ROOT)
        self.assertEqual(packages(command), ["./cmd/prifly", "./examples"])

    def test_union_includes_external_test_embeds_and_other_platform_consumers(self):
        package = {"Dir": ROOT + "/sample", "ImportPath": M + "/sample"}
        with patch.object(module, "run", side_effect=[
            json.dumps({**package, "TestEmbedFiles": ["native.txt"]}),
            json.dumps({**package, "Imports": [M + "/linux"]}),
            json.dumps({**package, "XTestEmbedFiles": ["portable.txt"], "TestImports": [M + "/darwin"]}),
        ]):
            self.assertEqual(module.packages()[M + "/sample"], {
                "dir": ROOT + "/sample",
                "imports": {M + "/linux", M + "/darwin"},
                "embeds": {"native.txt", "portable.txt"},
            })


class Snapshots(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = pathlib.Path(temp.name)
        self.git("init", "-q")
        self.write("README.md", "# Project\n")
        self.write("examples/README.md", "# Embedded\n")
        self.base = self.commit("Base")

    def git(self, *args):
        return subprocess.check_output([
            "git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
            "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", *args
        ], cwd=self.root, text=True).strip()

    def write(self, path, text):
        file = self.root / path
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(text, encoding="utf-8")

    def commit(self, message):
        self.git("add", "-A")
        self.git("commit", "-qm", message)
        return self.git("rev-parse", "HEAD")

    def check(self, *args):
        return subprocess.run(
            [sys.executable, "-B", module.__file__, "--base", self.base,
             "--go", "/unused/go", *args], cwd=self.root, capture_output=True, text=True,
        )

    def test_local_and_ci_check_the_same_plain_document_without_go(self):
        self.write("README.md", "# Project\n\n[Example](examples/README.md)\n")
        local = self.check("--verify")
        self.assertEqual(local.returncode, 0, local.stderr)
        self.assertIn("documentation README.md", local.stdout)
        self.commit("Update prose")
        for route in ("pr", "main"):
            self.assertEqual(self.check("--committed", "--ci-route", route).stdout.strip(), "docs")
        ci = self.check("--committed", "--verify")
        self.assertEqual(ci.returncode, 0, ci.stderr)
        self.assertIn("documentation README.md", ci.stdout)

    def test_make_commit_allows_staged_docs_and_refuses_dirty_bytes(self):
        source = pathlib.Path(module.__file__).resolve().parents[1]
        for name in ("Makefile", "scripts/ensure-ci-check.py", "scripts/test-changed.py",
                     "test/e2e/go_test_environment.py", "test/e2e/fixture_environment.py"):
            self.write(name, (source / name).read_text(encoding="utf-8"))
        self.write(".gitignore", ".cache/\n")
        self.commit("Install local checks")
        self.write("README.md", "# Edited document\n")
        self.git("add", "README.md")
        command = ["make", "check-commit", "GO=/unused/go"]
        checked = subprocess.run(command, cwd=self.root, capture_output=True, text=True)
        self.assertEqual(checked.returncode, 0, checked.stderr)
        self.assertIn("documentation README.md", checked.stdout)
        self.assertFalse((self.root / ".cache/verification/success.json").exists())
        self.write("README.md", "# Different working bytes\n")
        refused = subprocess.run(command, cwd=self.root, capture_output=True, text=True)
        self.assertNotEqual(refused.returncode, 0)
        self.assertIn("Git index differs", refused.stderr)

    def test_pr_and_local_select_the_same_impacted_packages(self):
        self.write("internal/local/store.go", "package local\n")
        self.commit("Add a package fixture")
        self.write("internal/local/store.go", "package local // edited\n")
        program = shutil.which("cat")
        graph = [
            {"Dir": str(self.root / "internal/local"), "ImportPath": M + "/internal/local"},
            {"Dir": str(self.root / "internal/runtime"), "ImportPath": M + "/internal/runtime",
             "TestImports": [M + "/internal/local"]},
            {"Dir": str(self.root / "cmd/prifly"), "ImportPath": M + "/cmd/prifly",
             "Imports": [M + "/internal/runtime"]},
            {"Dir": str(self.root / "internal/flow"), "ImportPath": M + "/internal/flow"},
        ]
        tool_dir = tempfile.TemporaryDirectory()
        self.addCleanup(tool_dir.cleanup)
        output = pathlib.Path(tool_dir.name, "graph")
        output.write_text("\n".join(map(json.dumps, graph)), encoding="utf-8")
        go = pathlib.Path(tool_dir.name, "go")
        go.write_text(f'#!/bin/sh\ntest "$1" = list || exit 1\nexec "{program}" "$TEST_GO_GRAPH"\n')
        go.chmod(0o755)
        env = dict(os.environ, TEST_GO_GRAPH=str(output))
        base = self.git("rev-parse", "HEAD")
        command = [sys.executable, "-B", module.__file__, "--base", base, "--go", str(go), "--verify", "--dry-run"]
        local = subprocess.check_output(command, cwd=self.root, env=env, text=True)
        self.commit("Update package")
        ci = subprocess.check_output(command + ["--committed"], cwd=self.root, env=env, text=True)
        self.assertEqual(local, ci)
        self.assertIn("test -timeout 20m ./cmd/prifly ./internal/local ./internal/runtime", ci)
        self.assertNotIn("./internal/flow", ci)

    def test_docs_gate_rejects_broken_relative_link(self):
        self.write("README.md", "# Project\n\n[Missing](does-not-exist.md)\n")
        checked = self.check("--verify")
        self.assertNotEqual(checked.returncode, 0)
        self.assertIn("missing local link target", checked.stderr)

    def test_embedded_doc_and_mixed_diff_enter_the_code_route(self):
        self.write("README.md", "# Project update\n")
        self.write("examples/README.md", "# Embedded update\n")
        self.commit("Update docs and embedded data")
        self.assertEqual(self.check("--committed", "--ci-route", "pr").stdout.strip(), "affected")
        self.assertEqual(self.check("--committed", "--ci-route", "main").stdout.strip(), "full")

    def test_rename_and_mode_change_do_not_enter_docs_route(self):
        self.git("mv", "README.md", "README-new.md")
        self.commit("Rename README")
        self.assertEqual(self.check("--committed", "--ci-route", "main").stdout.strip(), "full")
        self.git("reset", "--hard", self.base)
        (self.root / "README.md").chmod(0o755)
        self.commit("Make README executable")
        self.assertEqual(self.check("--committed", "--ci-route", "main").stdout.strip(), "full")

    def test_ci_changes_use_full_verify_on_pr(self):
        self.write(".github/workflows/example.yml", "name: Example\n")
        self.commit("Change CI")
        self.assertEqual(self.check("--committed", "--ci-route", "pr").stdout.strip(), "full")

    def test_missing_and_non_ancestor_base_require_full_verification(self):
        missing = self.check("--committed", "--ci-route", "pr", "--base", "0" * 40)
        self.assertEqual(missing.stdout.strip(), "full")
        self.write("README.md", "# Other branch\n")
        other = self.commit("Other branch")
        self.git("reset", "--hard", self.base)
        self.write("README.md", "# Candidate\n")
        self.commit("Candidate")
        self.assertEqual(self.check("--committed", "--ci-route", "pr", "--base", other).stdout.strip(), "full")

    def test_ci_uses_committed_tree_and_local_checks_see_untracked_inputs(self):
        self.write("README.md", "# Project update\n")
        self.commit("Docs only")
        self.write("unknown.input", "not committed\n")
        self.assertEqual(self.check("--committed", "--ci-route", "main").stdout.strip(), "docs")
        local = self.check("--verify")
        self.assertIn("Go toolchain not found", local.stderr)


if __name__ == "__main__":
    unittest.main()
