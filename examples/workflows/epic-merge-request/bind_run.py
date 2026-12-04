#!/usr/bin/env python3
"""Exercise bind-run with a resumed publication, real Git and a local GitLab fixture."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import sys
import tempfile
from unittest.mock import patch

from demo import ARTIFACTS, HERE, git, prepare_repository, scratch_root, shared


def install_publication(demo):
    profile = demo.project / ".prifly/project.yaml"
    source = profile.read_text(encoding="utf-8").replace(
        "packages:\n", "packages:\n  publication: {source: .prifly/workflows/publication}\n", 1
    )
    profile.write_text(source + """  publication:
    kind: workflow
    title: Publish a reviewed change
    description: Resume a stopped publication at the accepted frontier.
    workflow: .prifly/workflows/publication/workflow.yaml
    workspace: worktree
""", encoding="utf-8")
    folder = demo.project / ".prifly/workflows/publication"
    shutil.copytree(HERE / "publication", folder)
    (folder / "schemas").mkdir()
    shutil.copyfile(ARTIFACTS / "report/schemas/report.yaml", folder / "schemas/epic-report.yaml")


def take(demo, run):
    task = demo.call("session", "task", "--run", run)
    if task.get("take_command"):
        demo.call("session", "take", "--run", run, "--attempt", task["attempt_id"], "--host", "codex-cli")
        task = demo.call("session", "task", "--run", run)
    return task


def submit(demo, task, verdict, report=None, summary="Local publication fixture"):
    form = demo.call("session", "submit", "--template", "--run", task["run_id"], "--attempt", task["attempt_id"])
    result = form["result"]
    result.update(verdict=verdict, summary=summary, outputs={})
    ref = None
    if report is not None:
        data = json.dumps(report, sort_keys=True, separators=(",", ":")).encode()
        slot = task["context"]["outputs"]["report"]
        (Path(task["workspace"]) / slot["path"]).write_bytes(data)
        ref = {"artifact_id": slot["artifact_id"], "revision": slot["revision"],
               "digest": "sha256:" + hashlib.sha256(data).hexdigest()}
        result["outputs"]["report"] = ref
    if task.get("question_report") == "required":
        form["answered_questions"] = []
    demo.call("session", "submit", "--file", demo.json_file("publication-result.json", form))
    demo.call("run", "drive", task["run_id"])
    return ref


class PublicationFixture:
    """The fixture's Git remote and one GitLab MR record both live in scratch."""

    def __init__(self, demo):
        self.remote = demo.directory / "git-remote"
        self.remote.mkdir()
        git(self.remote, "init", "--bare")
        self.mr = demo.directory / "mr.json"
        self.push_log = demo.directory / "push.log"

    def publish(self, workspace, commit):
        assert not self.mr.exists()
        assert git(workspace, "rev-parse", "HEAD") == commit
        with self.push_log.open("a", encoding="utf-8") as log:
            log.write(f"{commit}\n")
        git(workspace, "push", str(self.remote), "HEAD:refs/heads/published")
        self.mr.write_text(json.dumps({"name": "mr-1", "state": "draft", "target_branch": "epic",
                                      "source_commit": commit}), encoding="utf-8")

    def merge(self, repository):
        result = json.loads(self.mr.read_bytes())
        assert result["state"] == "draft"
        candidate = git(self.remote, "rev-parse", "refs/heads/published")
        assert result["source_commit"] == candidate
        git(repository, "merge", "--ff-only", candidate)
        result.update(state="merged", merge_commit=git(repository, "rev-parse", "HEAD"))
        self.mr.write_text(json.dumps(result), encoding="utf-8")

    def verify(self, repository, result):
        mr = json.loads(self.mr.read_bytes())
        if mr["state"] != "merged" or mr["target_branch"] != "epic":
            return None
        assert mr["name"] == result["name"]
        assert result["sources"] == [mr["source_commit"]]
        for commit in (mr["source_commit"], mr["merge_commit"]):
            git(repository, "merge-base", "--is-ancestor", commit, "refs/heads/epic")
        assert git(repository, "show", "epic:feature.txt") == "Reviewed publication"
        return mr


def prepare_case(binary, root, chat_url=None):
    demo = shared.Demo(binary, root)
    prepare_repository(demo)
    install_publication(demo)
    contract = demo.result_schema("publication", "example:workflow/epic-publication")
    task = shared.task_descriptor(contract, "A")
    task["launches"] = ["publication"]
    task["result"]["verifier"] = "gitlab-merge"
    report_schema = demo.result_schema()
    tasks = [task, shared.task_descriptor(report_schema, "B", ["A"])]
    if chat_url:
        tasks.append(shared.task_descriptor(report_schema, "C"))
        demo.open(tasks, parallelism=1)
        demo.command("open-chat", "A", operation_id="fixture:open-a")
        demo.command("chat-created", "A", operation_id="fixture:open-a",
                     chat_id="fixture:a", chat_url=chat_url)
    else:
        demo.open(tasks)
        demo.tick()
    original = demo.launch("A")
    source = original["run_id"]

    review = submit(demo, take(demo, source), "pass", {"name": "checks-accepted"})
    commit_task = take(demo, source)
    assert commit_task["context"]["inputs"]["review"]["ref"] == review
    workspace = Path(original["workspace_path"])
    (workspace / "feature.txt").write_text("Reviewed publication\n", encoding="utf-8")
    git(workspace, "add", "feature.txt")
    git(workspace, "commit", "-m", "Record reviewed change")
    commit = git(workspace, "rev-parse", "HEAD")
    committed = submit(demo, commit_task, "pass", {"name": "commit", "sources": [commit]})
    submit(demo, take(demo, source), "blocked")
    waiting = demo.task("A")
    assert waiting["status"] == "waiting_retry"
    assert waiting["state"]["run_id"] == source

    return demo, original, waiting, review, committed, commit


def run_case(binary, root, depth=1):
    demo, original, waiting, review, committed, commit = prepare_case(binary, root)
    source = original["run_id"]
    workspace = Path(original["workspace_path"])
    parent = source
    origins = {"review": review, "commit": committed}
    for hop in range(depth):
        args = ("--source-run", parent, "--launch", "publication", "--host", "codex-cli")
        prepared = demo.call("project", "continue", "--prepare", *args, project=True)
        resumed = demo.call("project", "continue", *args, "--expected-launch-digest", prepared["review_digest"],
                            "--allow-execution", project=True)
        target = resumed["run_id"]
        assert parent != target
        assert resumed["workspace_path"] == original["workspace_path"]
        publication = take(demo, target)
        recovery = demo.call("run", "status", target)["run"]["recovery"]
        assert recovery["source_run_id"] == parent
        carried = recovery["root_output_refs"]
        assert publication["context"]["inputs"]["commit"]["ref"] == carried["commit"]["report"]
        for stage, origin in origins.items():
            copy = carried[stage]["report"]
            assert copy["digest"] == origin["digest"]
            descriptor = demo.call("artifact", "inspect", "--ref", demo.json_file(f"{stage}-ref.json", copy))
            assert descriptor["artifact"]["provenance"] == [origin]
        if hop + 1 < depth:
            submit(demo, publication, "blocked")
            parent = target
            origins = {stage: carried[stage]["report"] for stage in origins}
    service = PublicationFixture(demo)
    service.publish(workspace, commit)
    accepted = submit(demo, publication, "pass", {"name": "mr-1", "sources": [commit]})
    target_state = demo.call("run", "status", target)["run"]
    assert target_state["outcome"] == "succeeded"
    assert target_state["recovery"]["source_run_id"] == parent
    assert target_state["recovery"]["root_output_refs"] == carried

    ticket = demo.json_file("foreign-task.json", {"name": "foreign"})
    foreign = demo.call("project", "start", "--launch", "report", "--input", f"task={ticket}",
                        "--allow-execution", project=True)["run_id"]
    assert demo.call("run", "status", foreign)["run"]["outcome"] == "succeeded"
    before = demo.view()
    histories = {run: demo.call("run", "events", run, "--limit", 1000)["view"]["events"] for run in (source, target)}
    assert all(histories.values())
    runs = demo.call("run", "list")["runs"]
    assert service.push_log.read_text() == f"{commit}\n"
    draft = service.mr.read_bytes()

    bind = {"schema_version": "epic-command/2", "action": "bind-run", "command_id": "fixture:bind-run",
            "orchestrator_run_id": demo.run_id, "task_id": "A", "expected_version": before["version"],
            "source_run_id": source, "target_run_id": target}
    command = ("project", "epic", "command", "--file")
    for change, code in (({"target_run_id": foreign}, "epic_binding_unrelated"),
                         ({"expected_version": before["version"] - 1}, "epic_version_conflict"),
                         ({"schema_version": "epic-command/1"}, "epic_command_invalid"),
                         ({"target_run_id": source}, "epic_command_invalid"),
                         ({"target_run_id": ""}, "epic_command_invalid")):
        path = demo.json_file("invalid-bind.json", {**bind, **change})
        demo.expect_problem(code, *command, path, project=True)
        assert demo.view() == before

    capitalized = {**bind, "Action": bind["action"]}
    del capitalized["action"]
    invalid = demo.json_file("capitalized-bind.json", capitalized)
    demo.expect_problem("epic_command_invalid", *command, invalid, project=True)
    assert demo.view() == before

    path = demo.json_file("bind-run.json", bind)
    receipt = demo.call(*command, path, project=True)
    assert demo.call(*command, path, project=True) == receipt
    for other in (foreign, source):
        changed = demo.json_file("changed-bind.json", {**bind, "target_run_id": other})
        demo.expect_problem("command_conflict", *command, changed, project=True)
    current = demo.task("A")
    assert current["state"]["run_history"] == [source]
    assert current["state"]["run_id"] == target
    assert current["state"]["chat"] == waiting["state"]["chat"]
    assert demo.view()["host"] == before["host"]
    assert current["status"] == "waiting_confirmation"
    assert demo.task("B")["blocked_by"] == ["A"]
    assert demo.call("run", "list")["runs"] == runs
    assert {run: demo.call("run", "events", run, "--limit", 1000)["view"]["events"] for run in histories} == histories
    assert service.push_log.read_text() == f"{commit}\n"
    assert service.mr.read_bytes() == draft

    run, ref, result = demo.result("A")
    assert (run, ref) == (target, accepted)
    assert service.verify(demo.project, result) is None
    service.merge(demo.project)
    evidence = service.verify(demo.project, result)
    confirmation = {"run_id": run, "result": ref, "verifier": "gitlab-merge", "evidence": evidence}
    for change in ({"run_id": source}, {"result": review}, {"verifier": "other-verifier"}):
        wrong = {"schema_version": "epic-command/1", "action": "confirm", "command_id": "fixture:invalid-confirm",
                 "orchestrator_run_id": demo.run_id, "task_id": "A", "expected_version": demo.view()["version"],
                 "confirmation": {**confirmation, **change}}
        wrong["command_id"] += ":" + next(iter(change))
        path = demo.json_file("invalid-confirm.json", wrong)
        demo.expect_problem("epic_confirmation_invalid", *command, path, project=True)
        assert demo.task("B")["blocked_by"] == ["A"]
    demo.command("confirm", "A", confirmation=confirmation)
    assert demo.task("B")["status"] == "ready"
    print(f"bind-run ({depth} continuation hops): carried artifacts, both journals, stable chat, single Draft MR, confirmed dependency")


def run_live_case(binary, root):
    chat_url = "codex://threads/fixture-a"
    demo, original, waiting, *_ = prepare_case(binary, root, chat_url)
    source = original["run_id"]
    demo.command("open-chat", "C", operation_id="fixture:open-c")
    demo.command("chat-created", "C", operation_id="fixture:open-c", chat_id="fixture:c")
    args = ("project", "continue", "--source-run", source, "--launch", "publication", "--host", "codex-cli",
            "--command-id", "fixture:continue-a")
    with patch.dict(os.environ, {"PRIFLY_CHAT_URL": "codex://threads/foreign"}):
        foreign_review = demo.call(*args, "--prepare", project=True)
        assert not foreign_review.get("epic_task")
        assert demo.task("A")["state"]["run_id"] == source

    with patch.dict(os.environ, {"PRIFLY_CHAT_URL": chat_url}):
        prepared = demo.call(*args, "--prepare", project=True)
        assert prepared["epic_task"]["task_id"] == "A"
        start = (*args, "--expected-launch-digest", prepared["review_digest"], "--allow-execution")
        continuation = demo.call(*start, project=True)
        current = continuation["run_id"]
        assert continuation["workspace_path"] == original["workspace_path"]
        queued = demo.task("A")
        assert queued["state"]["run_id"] == current and queued["state"]["run_history"] == [source]
        assert queued["state"]["chat"]["id"] == waiting["state"]["chat"]["id"]
        assert queued["status"] == "waiting_capacity", queued
        demo.call("run", "drive", current)
        assert demo.task("A")["status"] == "waiting_capacity"
        assert demo.call("run", "status", current)["run"]["attempts"] == {}
        assert demo.call(*start, project=True)["run_id"] == current
        demo.expect_problem("command_conflict", *start, "--allow-duplicate-continuation", project=True)
        assert demo.task("A")["state"]["run_history"] == [source]

        demo.command("close-task", "C", reason="Free the occupied slot")
        demo.tick()
        assert demo.task("A")["status"] == "working"
        submit(demo, take(demo, current), "blocked", summary="The second attempt stopped at publication")
        retry = demo.task("A")
        assert retry["status"] == "waiting_retry" and retry["run_outcome"] == "partial"
        assert retry["state"]["run_id"] == current and retry["reason"] == "The second attempt stopped at publication", retry

        args = ("project", "continue", "--source-run", current, "--launch", "publication", "--host", "codex-cli",
                "--command-id", "fixture:continue-a-again")
        prepared = demo.call(*args, "--prepare", project=True)
        last = demo.call(*args, "--expected-launch-digest", prepared["review_digest"], "--allow-execution", project=True)
        last_id = last["run_id"]
        submit(demo, take(demo, last_id), "pass", {"name": "accepted-publication"})
        completed = demo.task("A")
        assert completed["status"] == "waiting_confirmation" and completed["state"]["run_id"] == last_id
        assert completed["state"]["run_history"] == [source, current]
        assert demo.task("B")["status"] == "blocked"
        run_id, result, _ = demo.result("A")
        demo.command("confirm", "A", confirmation={
            "run_id": run_id, "result": result, "verifier": "gitlab-merge", "evidence": {"checked": True}})
        assert demo.task("A")["status"] == "confirmed" and demo.task("B")["status"] == "ready"
    print("epic continuation: bound chat, same worktree, slot, idempotent start, retry cause and confirmation")


if __name__ == "__main__":
    for hops in (1, 2):
        with tempfile.TemporaryDirectory(prefix="prifly-bind-run-", dir=scratch_root()) as directory:
            run_case(sys.argv[1], Path(directory), hops)
    with tempfile.TemporaryDirectory(prefix="prifly-live-continuation-", dir=scratch_root()) as directory:
        run_live_case(sys.argv[1], Path(directory))
