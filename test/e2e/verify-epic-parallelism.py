"""Resize a live epic and observe task slots, Git worktrees and a stage resource."""

import argparse
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time

from fixture_environment import cli_environment, scratch_root


WORKFLOWS = Path(__file__).resolve().parents[2] / "examples" / "workflows"
sys.path.insert(0, str(WORKFLOWS / "epic-artifacts"))
from demo import Demo, task_descriptor


def prepare(demo):
    demo.setup()
    profile = demo.project / ".prifly/project.yaml"
    profile.write_text(profile.read_text(encoding="utf-8").replace("prifly-project-profile/4", "prifly-project-profile/5") + """
worktree_naming:
  template: "{project}-{source}-{id}"
  inputs:
    worktree: {schema: .prifly/naming/worktree.schema.json}
  bindings:
    project: {value: demo}
    source: {naming_input: worktree, pointer: /source}
    id: {naming_input: worktree, pointer: /id}
""", encoding="utf-8")
    naming_schema = demo.project / ".prifly/naming/worktree.schema.json"
    naming_schema.parent.mkdir()
    naming_schema.write_text(json.dumps({
        "$schema": "https://json-schema.org/draft/2020-12/schema",
        "type": "object", "required": ["source", "id"], "additionalProperties": False,
        "properties": {"source": {"type": "string"}, "id": {"type": "string"}},
    }), encoding="utf-8")
    report = demo.project / ".prifly/workflows/report"
    checkout = WORKFLOWS / "epic-merge-request/checkout"
    shutil.copytree(checkout / "contexts", report / "contexts")
    shutil.copyfile(checkout / "steps/checkout.yaml", report / "steps/checkout.yaml")
    workflow = report / "workflow.yaml"
    source = workflow.read_text(encoding="utf-8")
    source = source.replace("    adapter:", "    assisted: core:adapter/assisted-session@1.0.0\n    adapter:")
    source = source.replace("entry: report", "entry: ordinary").replace("max_step_instances: 1", "max_step_instances: 2")
    source = source.replace("timeout_ms: 30000", "timeout_ms: 190000")
    source = source.replace("stages:\n", """stages:
  ordinary:
    kind: step
    step_ref: "{{step_epic-mr-checkout}}"
    input_bindings: {task: $inputs.task}
    on: {pass: report, fail: rejected, needs_revision: rejected, no_work: rejected}
    on_error: rejected
""")
    workflow.write_text(source, encoding="utf-8")
    worker = report / "files/worker.mjs"
    worker.write_text(worker.read_text(encoding="utf-8").replace("25000", "180000"), encoding="utf-8")

    # Delay the response after the external chat exists, so a resize can win
    # the version check before the running host records the chat ID.
    adapter = demo.adapter.read_text(encoding="utf-8").replace("import sys", "import sys\nimport time")
    adapter = adapter.replace("        lost_reply =", """        if task["definition"]["id"] == "B":
            Path(".prifly/fixture-b-created").touch()
            deadline = time.monotonic() + 45
            while not Path(".prifly/fixture-b-reply").exists():
                if time.monotonic() >= deadline:
                    raise RuntimeError("the test did not release the chat response")
                time.sleep(0.025)
        lost_reply =""")
    demo.adapter.write_text(adapter, encoding="utf-8")

    def git(*args):
        return subprocess.check_output(["git", "-C", str(demo.project), *args], text=True, timeout=20).strip()

    git("init", "-q", "--initial-branch=epic")
    (demo.project / "fixture.txt").write_text("base checkout\n", encoding="utf-8")
    git("add", "fixture.txt")
    git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "base")
    return git("rev-parse", "HEAD")


def submit_ordinary(demo, run, identity):
    run_id = run["run_id"]
    handoff = demo.call("session", "task", "--run", run_id)
    args = ("--run", run_id, "--attempt", handoff["attempt_id"])
    demo.call("session", "take", *args)
    handoff = demo.call("session", "task", *args)
    assert (Path(run["workspace_path"]) / "fixture.txt").is_file()
    output = handoff["context"]["outputs"]["report"]
    data = json.dumps({"name": identity, "sources": []}).encode()
    (Path(handoff["workspace"]) / output["path"]).write_bytes(data)
    submission = demo.call("session", "submit", "--template", *args)
    submission["result"].update(verdict="pass", summary="Read the fixture worktree", outputs={
        "report": {"artifact_id": output["artifact_id"], "revision": output["revision"],
                   "digest": "sha256:" + hashlib.sha256(data).hexdigest()},
    })
    if handoff.get("question_report") == "required":
        submission["answered_questions"] = []
    demo.call("session", "submit", "--file", demo.json_file(f"{identity}-ordinary.json", submission))


def verify(binary, root):
    demo = Demo(binary, root)
    commit = prepare(demo)
    schema = demo.result_schema()
    release_a, release_b = root / "release-a", root / "release-b"
    demo.open([task_descriptor(schema, name, inputs={"task": {"value": value}})
               for name, value in (("A", {"name": "A", "gate": str(release_a)}),
                                   ("B", {"name": "B", "gate": str(release_b)}),
                                   ("C", {"name": "C"}))], parallelism=1)
    host = subprocess.Popen(demo.args("project", "epic", "host", "--watch", "--run", demo.run_id,
                                      "--adapter", demo.adapter, "--allow-execution", project=True),
                            cwd=demo.project, env=cli_environment(), stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    b_created = demo.project / ".prifly/fixture-b-created"
    b_reply = demo.project / ".prifly/fixture-b-reply"

    def wait_for(check):
        deadline = time.monotonic() + 45
        while time.monotonic() < deadline:
            if host.poll() is not None:
                raise RuntimeError(host.communicate()[1])
            value = check()
            if value:
                return value
            time.sleep(0.2)
        view = demo.view()
        tasks = {task["definition"]["id"]: task["status"] for task in view["tasks"]}
        attempts = {}
        for task in view["tasks"]:
            if run_id := task["state"].get("run_id"):
                run = demo.call("run", "status", run_id)["run"]
                attempts[task["definition"]["id"]] = [
                    (attempt["status"], (attempt.get("process_outcome") or {}).get("stop_reason"))
                    for attempt in run.get("attempts", {}).values()
                ]
        raise AssertionError(f"Timed out at line {check.__code__.co_firstlineno}: {tasks}, attempts {attempts}")

    def resize(limit, command):
        return demo.call("project", "epic", "set-parallelism", "--run", demo.run_id, "--parallelism", limit,
                         "--expected-version", demo.view()["version"], "--command-id", command, project=True)

    def holds_heavy(run):
        capacity = demo.call("capacity", "show")
        return any(capacity["held"].get(slot) == run["run_id"] for slot in capacity["resources"].get("heavy", ()))

    def launch_in_named_worktree(identity):
        task_id = f"ticket-{identity.lower()}"
        naming = demo.json_file(f"{identity}-naming.json", {"source": "tracker", "id": task_id})
        run = demo.launch(identity, more=("--workspace", "worktree", "--workspace-commit", commit,
                                          "--naming-input", f"worktree={naming}"))
        name = f"demo-tracker-{task_id}"
        expected = demo.state / ".prifly/work/claims" / name
        assert Path(run["workspace_path"]) == expected, run["workspace_path"]
        branch = subprocess.check_output(["git", "-C", str(expected), "branch", "--show-current"],
                                         text=True, timeout=20).strip()
        assert branch == f"prifly/{name}", branch
        return run

    try:
        wait_for(lambda: demo.task("A")["status"] == "choosing_workflow")
        a = launch_in_named_worktree("A")
        a_chat = demo.task("A")["state"]["chat"]
        assert demo.task("B")["status"] == "waiting_capacity"
        submit_ordinary(demo, a, "A")
        wait_for(lambda: holds_heavy(a))

        assert resize(2, "example:raise")["result"]["parallelism"] == 2
        wait_for(b_created.exists)
        resize(1, "example:lower-during-open")
        b_reply.touch()
        wait_for(lambda: demo.task("B")["status"] == "choosing_workflow")
        b = launch_in_named_worktree("B")
        b_chat = demo.task("B")["state"]["chat"]
        assert a["workspace_path"] != b["workspace_path"]
        assert len(list((demo.project / ".prifly").glob("fixture-chat-*.json"))) == 2
        submit_ordinary(demo, b, "B")
        wait_for(lambda: demo.task("B")["status"] == "waiting_resource")
        assert holds_heavy(a)
        assert demo.task("B")["resource_wait"]["resources"] == [{"name": "heavy", "limit": 1}]

        resize(2, "example:raise-with-both-slots-held")
        assert resize(1, "example:lower")["result"]["parallelism"] == 1
        assert demo.view()["parallelism"] == 1
        assert demo.task("C")["status"] == "waiting_capacity"
        release_a.touch()
        wait_for(lambda: holds_heavy(b))
        wait_for(lambda: demo.task("A")["status"] == "waiting_confirmation")
        demo.confirm("A")
        assert demo.task("C")["status"] == "waiting_capacity"
        for name, run, chat in (("A", a, a_chat), ("B", b, b_chat)):
            state = demo.task(name)["state"]
            assert state["run_id"] == run["run_id"] and state["chat"] == chat
            assert (Path(run["workspace_path"]) / "fixture.txt").is_file()
        release_b.touch()
        wait_for(lambda: demo.task("C")["status"] == "choosing_workflow")
        demo.confirm("B")
        c = launch_in_named_worktree("C")
        submit_ordinary(demo, c, "C")
        wait_for(lambda: demo.task("C")["status"] == "waiting_confirmation")
        demo.confirm("C")
        stdout, stderr = host.communicate(timeout=25)
        assert host.returncode == 0, stderr
        view = json.loads(stdout)
        assert view["orchestrator_run_id"] == demo.run_id and view["status"] == "succeeded", view
    finally:
        for gate in (b_reply, release_a, release_b):
            gate.touch()
        if host.poll() is None:
            host.terminate()
            host.communicate(timeout=25)
    print("Epic raised and lowered · same host, Runs, chats and separate worktrees · heavy released B")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, type=Path)
    with tempfile.TemporaryDirectory(prefix="prifly-epic-parallelism-", dir=scratch_root()) as directory:
        verify(parser.parse_args().binary, Path(directory))
