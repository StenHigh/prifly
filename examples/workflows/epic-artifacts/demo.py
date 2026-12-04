#!/usr/bin/env python3
"""Run the documented Git-free epic through the public CLI."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time

sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "test" / "e2e"))
from fixture_environment import cli_environment, scratch_root


HERE = Path(__file__).resolve().parent


class Demo:
    def __init__(self, binary, directory):
        self.binary = str(Path(binary).resolve())
        self.directory = directory
        self.project = directory / "project"
        self.project.mkdir()
        self.state = directory / "authority"
        self.counter = 0
        self.run_id = None

    def args(self, *args, project=False):
        prefix = [self.binary, "--project", str(self.state)]
        suffix = ["--repository", str(self.project)] if project else []
        return prefix + [str(item) for item in args] + suffix + ["--json"]

    def call(self, *args, project=False):
        command = self.args(*args, project=project)
        response = subprocess.run(command, env=cli_environment(), capture_output=True, text=True, timeout=45, cwd=self.project)
        if response.returncode:
            raise RuntimeError(f"{command[3:]} returned {response.returncode}\n{response.stderr[-4000:]}")
        return json.loads(response.stdout)

    def expect_problem(self, code, *args, project=False):
        response = subprocess.run(self.args(*args, project=project), env=cli_environment(), capture_output=True, text=True,
                                  timeout=45, cwd=self.project)
        assert response.returncode != 0 and json.loads(response.stderr)["code"] == code, response.stderr

    def json_file(self, name, payload):
        path = self.directory / name
        path.write_text(json.dumps(payload) + "\n", encoding="utf-8")
        return path

    def setup(self, example=HERE, extra_packages=()):
        self.call("project", "init", "--state-root", self.state, "--host", "codex-cli", project=True)
        profile = self.project / ".prifly"
        shutil.copyfile(example / "project.yaml", profile / "project.yaml")
        for package in ("coordinator", "report", *extra_packages):
            source = example / package
            shutil.copytree(source if source.exists() else HERE / package, profile / "workflows" / package)
        node = subprocess.check_output(["node", "-p", "process.execPath"], text=True).strip()
        self.call("project", "local", "set", "--allow-executable", f"node={node}", project=True)
        self.call("capacity", "set", "--capacity", "4", "--reason", "Two parallel example tasks")
        self.adapter = self.directory / "fixture-host"
        shutil.copyfile(HERE / "fixture-host.py", self.adapter)
        self.adapter.chmod(0o755)

    def result_schema(self, package="report", workflow="example:workflow/epic-report"):
        build = self.directory / f"compiled-{package}"
        self.call("project", "compile", "--package", package, "--output", build, project=True)
        for path in build.rglob("*.json"):
            data = json.loads(path.read_text(encoding="utf-8"))
            if data.get("id") == workflow:
                return data["outputs"]["report"]["schema_ref"]
        raise RuntimeError(f"compiled workflow {workflow} is missing")

    def start_coordinator(self, epic_id, *name_options):
        ticket = self.json_file("ticket.json", {"status": "pending"})
        start = self.call("project", "start", "--launch", "coordinator", "--epic-id", epic_id,
                          "--input", f"ticket={ticket}", *name_options, project=True)
        return start["run_id"]

    def open(self, tasks, parallelism=2, epic_id="report-demo"):
        self.run_id = self.start_coordinator(epic_id)
        graph = self.json_file("epic.json", {
            "schema_version": "epic-plan/1", "orchestrator_run_id": self.run_id,
            "completion_stage": "wait", "approved_by": "operator", "host": "codex-cli",
            "answerers": ["operator"], "parallelism": parallelism, "tasks": tasks,
        })
        self.call("project", "epic", "open", "--command-id", "example:open", "--file", graph, project=True)

    def view(self):
        return self.call("project", "epic", "show", "--run", self.run_id, project=True)

    def task(self, identity):
        return next(task for task in self.view()["tasks"] if task["definition"]["id"] == identity)

    def tick(self):
        return self.call("project", "epic", "host", "--run", self.run_id,
                         "--adapter", self.adapter, "--allow-execution", project=True)

    def command(self, action, task_id="", **payload):
        self.counter += 1
        command = {"schema_version": "epic-command/1", "orchestrator_run_id": self.run_id,
                   "command_id": f"example:{self.counter}", "action": action,
                   "expected_version": self.view()["version"], **payload}
        if task_id:
            command["task_id"] = task_id
        path = self.json_file("epic-command.json", command)
        return self.call("project", "epic", "command", "--file", path, project=True)

    def launch(self, identity, background=False, more=(), replay=False):
        task = self.task(identity)
        bound = ("--launch", task["definition"]["launches"][0], "--host", "codex-cli",
                 "--epic-run", self.run_id, "--epic-task", identity, "--epic-chat", task["state"]["chat"]["id"],
                 "--allow-execution", *more)
        prepared = self.call("project", "questionnaire", "--prepare", *bound, project=True)
        args = ("project", "start", *bound, "--command-id", f"example:start:{identity}",
                "--expected-launch-digest", prepared["review_digest"])
        if background:
            return subprocess.Popen(self.args(*args, project=True), env=cli_environment(), stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                    text=True, cwd=self.project)
        started = self.call(*args, project=True)
        if replay:
            replayed = self.call(*args, project=True)
            assert replayed["schema_version"] == "epic-launch-replay/1"
            assert replayed["run_id"] == started["run_id"]
        return started

    def result(self, identity):
        run_id = self.task(identity)["state"]["run_id"]
        status = self.call("run", "status", run_id)
        if status["run"]["outcome"] != "succeeded":
            raise RuntimeError(f"{identity} did not succeed: {status['run']['status']}")
        ref = status["run"]["output_artifacts"]["report"]
        output = self.directory / f"{identity}-report.json"
        reference = self.json_file(f"{identity}-ref.json", ref)
        self.call("artifact", "export", "--ref", reference, "--output", output)
        return run_id, ref, json.loads(output.read_text(encoding="utf-8"))

    def confirm(self, identity, sources=()):
        run_id, ref, report = self.result(identity)
        assert report == {"name": identity, "sources": list(sources)}, report
        self.command("confirm", identity, confirmation={"run_id": run_id, "result": ref,
                     "verifier": "report-check", "evidence": {"checked_sources": report["sources"]}})


def task_descriptor(schema, identity, dependencies=(), inputs=None):
    return {
        "id": identity,
        "description": f"Produce and verify report {identity}",
        "depends_on": list(dependencies),
        "launches": ["report"],
        "inputs": inputs or {"task": {"value": {"name": identity}}},
        "result": {"output": "report", "schema": schema, "verifier": "report-check"},
    }


def run_example(binary, root):
    demo = Demo(binary, root)
    demo.setup()
    schema = demo.result_schema()
    gate = root / "release-b"
    demo.open([
        task_descriptor(schema, "A"),
        task_descriptor(schema, "B", ["A"], {"task": {"value": {"name": "B", "gate": str(gate)}}}),
        task_descriptor(schema, "C", ["A"]),
        task_descriptor(schema, "D", ["B", "C"], {"task": {"value": {"name": "D"}},
                                                 "left": {"dependency": "B"}, "right": {"dependency": "C"}}),
    ])
    (demo.project / ".prifly/fixture-lose-chat-reply").touch()
    lost = subprocess.run(demo.args("project", "epic", "host", "--run", demo.run_id, "--adapter", demo.adapter,
                                    "--allow-execution", project=True), env=cli_environment(), capture_output=True, timeout=45)
    assert lost.returncode != 0
    assert demo.task("A")["status"] == "reconcile"
    demo.tick()
    assert demo.task("A")["status"] == "choosing_workflow"
    assert len(list((demo.project / ".prifly").glob("fixture-chat-*.json"))) == 1
    demo.command("wait-launch", "A", reason="Wait for the operator to choose the launch")
    waiting = demo.view()
    assert demo.view()["cut"] == waiting["cut"]
    assert demo.task("A")["status"] == "waiting_human"
    assert not demo.task("A")["state"].get("run_id")
    demo.command("resume-launch", "A", reason="The operator selected the report launch")
    demo.launch("A", replay=True)
    demo.confirm("A")
    demo.tick()
    demo.tick()
    process = demo.launch("B", background=True)
    try:
        deadline = time.monotonic() + 18
        while not demo.call("capacity", "show").get("resources", {}).get("heavy"):
            if process.poll() is not None or time.monotonic() >= deadline:
                raise RuntimeError(f"B never acquired the resource: {process.communicate(timeout=5)[1]}")
            time.sleep(0.05)
        c_start = demo.launch("C")
        waiting = demo.task("C")
        assert waiting["status"] == "waiting_resource", waiting
        assert waiting["state"]["run_id"] == c_start["run_id"]
        assert not demo.call("run", "status", c_start["run_id"])["run"].get("attempts")
        assert demo.task("D")["blocked_by"] == ["B", "C"]
    finally:
        gate.touch()
        _, stderr = process.communicate(timeout=35)
        if process.returncode:
            raise RuntimeError(stderr)
    demo.command("pause")
    demo.tick()
    assert demo.task("C")["resource_wait"] == waiting["resource_wait"]
    demo.command("resume")
    # A fresh CLI process resumes C via its stored resource wait.
    demo.tick()
    assert demo.task("C")["state"]["run_id"] == c_start["run_id"]
    demo.confirm("B")
    assert demo.task("D")["blocked_by"] == ["C"]
    demo.confirm("C")
    demo.tick()
    demo.launch("D")
    demo.confirm("D", ["B", "C"])
    assert demo.tick()["status"] == "succeeded"
    assert demo.call("run", "status", demo.run_id)["run"]["outcome"] == "succeeded"
    print("A → (B, C) → D · resource wait kept C's Run ID · two results confirmed")


if __name__ == "__main__":
    executable = sys.argv[1] if len(sys.argv) == 2 else shutil.which("prifly")
    if not executable:
        raise SystemExit("Usage: python3 demo.py /absolute/path/to/prifly")
    if os.environ.get("PRIFLY_EPIC_EXAMPLE_DIR"):
        destination = Path(os.environ["PRIFLY_EPIC_EXAMPLE_DIR"]).resolve()
        destination.mkdir()
        run_example(executable, destination)
    else:
        with tempfile.TemporaryDirectory(prefix="prifly-epic-artifacts-", dir=scratch_root()) as directory:
            run_example(executable, Path(directory))
