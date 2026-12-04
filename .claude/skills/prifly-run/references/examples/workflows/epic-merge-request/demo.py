#!/usr/bin/env python3
"""Simulate a merge-request epic with real Git and a deterministic chat host."""

import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "test" / "e2e"))
from fixture_environment import scratch_root


HERE = Path(__file__).resolve().parent
ARTIFACTS = HERE.parent / "epic-artifacts"
loader = importlib.util.spec_from_file_location("artifact_example", ARTIFACTS / "demo.py")
shared = importlib.util.module_from_spec(loader)
loader.loader.exec_module(shared)


def git(project, *args):
    return subprocess.check_output(
        ["git", "-C", str(project), "-c", "user.name=Example", "-c", "user.email=example@example.invalid", *args],
        text=True, stderr=subprocess.PIPE, timeout=15,
    ).strip()


class MergeRequestFixture:
    """Use Git for the branch and a small local record for review/CI evidence."""

    def __init__(self, project):
        self.project = project
        self.path = project / ".prifly/fixture-mr-state.json"
        previous = json.loads(self.path.read_text(encoding="utf-8")) if self.path.is_file() else {}
        self.records = previous.get("records", {})
        self.in_flight = previous.get("in_flight", {})

    def save(self):
        staging = self.path.with_suffix(".tmp")
        staging.write_text(json.dumps({"records": self.records, "in_flight": self.in_flight}), encoding="utf-8")
        staging.replace(self.path)

    def create(self, name):
        branch = "mr-" + name
        git(self.project, "switch", "-c", branch, "epic")
        (self.project / f"{name}.txt").write_text(f"Change {name}\n", encoding="utf-8")
        git(self.project, "add", f"{name}.txt")
        git(self.project, "commit", "-m", f"Change {name}")
        git(self.project, "switch", "epic")
        self.records[name] = {"branch": branch, "target_branch": "epic", "state": "opened",
                              "checks": "running", "checks_commit": git(self.project, "rev-parse", branch),
                              "reviewed_commit": None, "open_findings": ["Fix the report"],
                              "write_allowed": True}
        self.save()

    def update(self, name):
        mr = self.records[name]
        git(self.project, "switch", mr["branch"])
        git(self.project, "rebase", "epic")
        (self.project / f"{name}.txt").write_text(f"Reviewed change {name}\n", encoding="utf-8")
        git(self.project, "add", f"{name}.txt")
        git(self.project, "commit", "-m", f"Fix review finding in {name}")
        git(self.project, "switch", "epic")
        self.set_checks(name, "running")

    def set_checks(self, name, status):
        mr = self.records[name]
        mr["checks"] = status
        mr["checks_commit"] = git(self.project, "rev-parse", mr["branch"])
        self.save()

    def review(self, name):
        mr = self.records[name]
        mr["reviewed_commit"] = git(self.project, "rev-parse", mr["branch"])
        mr["open_findings"] = []
        self.save()

    def merge(self, name, lose_reply=False):
        mr = self.records[name]
        target = mr["target_branch"]
        if target in self.in_flight:
            raise ValueError("merge_reconciliation_required")
        if mr["state"] == "merged":
            return mr.copy()
        head = git(self.project, "rev-parse", mr["branch"])
        if not mr["write_allowed"]:
            raise ValueError("merge_access_denied")
        if mr["reviewed_commit"] != head or mr["open_findings"]:
            raise ValueError("merge_review_required")
        if mr["checks_commit"] != head:
            raise ValueError("merge_checks_stale")
        if mr["checks"] != "passed":
            raise ValueError("merge_checks_" + mr["checks"])
        assert git(self.project, "branch", "--show-current") == target
        self.in_flight[target] = [name, head]
        self.save()
        try:
            git(self.project, "merge", "--ff-only", mr["branch"])
        except subprocess.CalledProcessError as error:
            del self.in_flight[target]
            self.save()
            raise ValueError("merge_conflict") from error
        mr.update(state="merged", merge_commit=git(self.project, "rev-parse", "HEAD"))
        if lose_reply:
            self.save()
            raise ValueError("merge_reply_lost")
        del self.in_flight[target]
        self.save()
        return mr.copy()

    def reconcile(self, name):
        mr = self.records[name]
        target = mr["target_branch"]
        assert self.in_flight[target] == [name, mr["merge_commit"]]
        assert mr["state"] == "merged"
        git(self.project, "merge-base", "--is-ancestor", mr["merge_commit"], target)
        del self.in_flight[target]
        self.save()


def expect_merge_refusal(service, identity, reason, **options):
    try:
        service.merge(identity, **options)
    except ValueError as error:
        assert str(error) == reason, error
    else:
        raise AssertionError(f"Merge of {identity} should wait for {reason}")


def prepare_repository(demo):
    git(demo.project, "init", "-b", "epic")
    (demo.project / "README.md").write_text("Temporary epic example\n", encoding="utf-8")
    git(demo.project, "add", "README.md")
    git(demo.project, "commit", "-m", "Start the epic branch")
    demo.setup(HERE, extra_packages=("review", "checkout"))
    workflows = demo.project / ".prifly/workflows"
    for package in ("review", "checkout"):
        (workflows / package / "schemas").mkdir()
        shutil.copyfile(ARTIFACTS / "report/schemas/report.yaml", workflows / package / "schemas/report.yaml")


def request_review_decision(demo, run_id):
    assert review_rounds(demo, run_id, "series") == 3
    task = demo.call("session", "task", "--run", run_id)
    if task.get("take_command"):
        demo.call("session", "take", "--run", run_id, "--attempt", task["attempt_id"])
        task = demo.call("session", "task", "--run", run_id)
    args = ["run", "decision", run_id, "request", "--attempt", task["attempt_id"],
            "--envelope-digest", task["envelope_digest"], "--decision", "continue_review",
            "--expected-run-version", task["run_version"], "--yield-execution"]
    demo.call(*args)


def review_rounds(demo, run_id, stage):
    run = demo.call("run", "status", run_id)["run"]
    return next(activation["repeat"]["iteration_count"] for activation in run["activations"].values()
                if activation["stage_id"] == stage)


def answer_in_chat(demo, identity, choice, verify_pause=False):
    waiting = demo.task(identity)
    request = waiting["pending_decision"]
    assert waiting["status"] == "waiting_human"
    response = {
        "schema_version": "epic-answer/1", "orchestrator_run_id": demo.run_id, "task_id": identity,
        "host": "codex-cli", "chat_id": waiting["state"]["chat"]["id"],
        "participant": "operator", "message_id": "fixture:" + waiting["pending_decision_digest"][7:],
        "decision": {"schema_version": "decision-answer/1", "run_id": waiting["state"]["run_id"],
                     "decision_id": request["decision_id"], "definition_digest": request["definition_digest"],
                     "request_digest": waiting["pending_decision_digest"],
                     "expected_run_version": waiting["run_version"], "value": choice},
    }
    if verify_pause:
        wrong = {**response, "participant": "unlisted-participant"}
        demo.expect_problem("epic_answer_denied", "project", "epic", "answer", "--file",
                            demo.json_file("unlisted-answer.json", wrong), project=True)
        assert demo.task(identity)["pending_decision_digest"] == waiting["pending_decision_digest"]
        demo.command("pause")
    answer_file = demo.project / ".prifly/fixture-answer.json"
    answer_file.write_text(json.dumps(response), encoding="utf-8")
    demo.tick()
    assert not demo.task(identity).get("pending_decision")
    if verify_pause:
        assert demo.view()["status"] == "paused"
        duplicate = demo.call("project", "epic", "answer", "--file", answer_file, project=True)
        assert duplicate.get("rejection") is None
        demo.command("resume")
    answer_file.unlink()
    demo.tick()
    return waiting["state"]["run_id"]


def submit_review_result(demo, identity, run_id, allowed):
    task = demo.call("session", "task", "--run", run_id)
    assert task["run_id"] == run_id
    assert task["decision_context"]["continue_review"] == ("yes" if allowed else "no")
    args = ["--run", run_id, "--attempt", task["attempt_id"]]
    if task.get("take_command"):
        demo.call("session", "take", *args)
        task = demo.call("session", "task", *args)
    submission = demo.call("session", "submit", "--template", *args)
    result = submission["result"]
    result.update(verdict="pass" if allowed else "fail", summary="Review outcome recorded", outputs={})
    if allowed:
        output = task["context"]["outputs"]["report"]
        data = json.dumps({"name": identity, "sources": []}).encode()
        (Path(task["workspace"]) / output["path"]).write_bytes(data)
        result["outputs"]["report"] = {"artifact_id": output["artifact_id"], "revision": output["revision"],
                                        "digest": "sha256:" + hashlib.sha256(data).hexdigest()}
    if task.get("question_report") == "required":
        submission["answered_questions"] = [{"question": "Run one more bounded review series",
                                             "answer": "yes" if allowed else "no",
                                             "basis": "decision", "decision_id": "continue_review"}]
    file = demo.json_file("review-submission.json", submission)
    demo.call("session", "submit", "--file", file)
    demo.tick()


def verify_merge(demo, service, identity):
    run_id, artifact, report = demo.result(identity)
    assert report["name"] == identity
    mr = service.records[identity]
    assert mr["state"] == "merged" and mr["target_branch"] == "epic"
    git(demo.project, "merge-base", "--is-ancestor", mr["merge_commit"], "epic")
    demo.command("confirm", identity, confirmation={"run_id": run_id, "result": artifact,
                 "verifier": "report-check", "evidence": {"state": mr["state"], "target_branch": mr["target_branch"],
                                                          "merge_commit": mr["merge_commit"], "mr": identity}})


def run_example(binary, root, decline=False):
    demo = shared.Demo(binary, root)
    prepare_repository(demo)
    schema = demo.result_schema()
    task = shared.task_descriptor
    review_schema = demo.result_schema("review", "example:workflow/epic-review")
    review_b = task(review_schema, "B", ["A"])
    review_b["launches"] = ["review"]
    review = task(review_schema, "C", ["A"])
    review["launches"] = ["review"]
    checkout_schema = demo.result_schema("checkout", "example:workflow/epic-mr-checkout")
    checkout = task(checkout_schema, "D", ["B", "C"], {"task": {"value": {"name": "D"}}})
    checkout["launches"] = ["checkout"]
    demo.open([task(schema, "A"), review_b, review, checkout])
    service = MergeRequestFixture(demo.project)
    demo.tick()
    demo.launch("A")
    demo.confirm("A")
    demo.tick()
    demo.tick()
    service.create("B")
    service.create("C")
    started_b = demo.launch("B")
    started = demo.launch("C")

    service.review("B")
    expect_merge_refusal(service, "B", "merge_checks_running")
    service.set_checks("B", "failed")
    expect_merge_refusal(service, "B", "merge_checks_failed")
    request_review_decision(demo, started_b["run_id"])
    original_b = answer_in_chat(demo, "B", "yes")
    assert original_b == started_b["run_id"]
    submit_review_result(demo, "B", original_b, allowed=True)
    service.set_checks("B", "passed")
    expect_merge_refusal(service, "B", "merge_reply_lost", lose_reply=True)
    service = MergeRequestFixture(demo.project)
    expect_merge_refusal(service, "C", "merge_reconciliation_required")
    service.reconcile("B")
    verify_merge(demo, service, "B")
    assert demo.task("D")["blocked_by"] == ["C"]

    service.review("C")
    service.set_checks("C", "passed")
    service.records["C"]["write_allowed"] = False
    expect_merge_refusal(service, "C", "merge_access_denied")
    service.records["C"]["write_allowed"] = True
    expect_merge_refusal(service, "C", "merge_conflict")
    request_review_decision(demo, started["run_id"])
    original = answer_in_chat(demo, "C", "no" if decline else "yes", verify_pause=True)
    assert original == started["run_id"]
    if decline:
        submit_review_result(demo, "C", original, allowed=False)
        assert demo.task("C")["run_outcome"] == "rejected"
        assert demo.task("C")["state"]["run_id"] == original
        assert demo.task("D")["blocked_by"] == ["C"]
        demo.command("close-task", "C", reason="The participant declined further review")
        assert demo.tick()["status"] == "failed"
        print("MR fixture · a negative chat answer ended the same Run · D stayed blocked")
        return
    service.update("C")
    expect_merge_refusal(service, "C", "merge_review_required")
    service.review("C")
    expect_merge_refusal(service, "C", "merge_checks_running")
    service.set_checks("C", "passed")
    submit_review_result(demo, "C", original, allowed=True)
    assert review_rounds(demo, original, "next-series") == 1
    assert demo.task("C")["state"]["run_id"] == original
    assert demo.task("D")["blocked_by"] == ["C"]
    service.merge("C")
    verify_merge(demo, service, "C")

    demo.tick()
    merged = git(demo.project, "rev-parse", "epic")
    result = demo.launch("D", more=("--workspace", "worktree", "--workspace-commit", merged))
    workspace = Path(result["workspace_path"])
    assert git(workspace, "rev-parse", "HEAD") == merged
    finish_checkout(demo, result["run_id"], workspace)
    demo.confirm("D", ["B", "C"])
    assert demo.tick()["status"] == "succeeded"
    assert demo.call("run", "status", demo.run_id)["run"]["outcome"] == "succeeded"
    print("MR fixture · C kept its Run ID after the chat answer · D used the confirmed epic commit")


def finish_checkout(demo, run_id, workspace):
    task = demo.call("session", "task", "--run", run_id)
    args = ["--run", run_id, "--attempt", task["attempt_id"]]
    demo.call("session", "take", *args)
    task = demo.call("session", "task", *args)
    submission = demo.call("session", "submit", "--template", *args)
    output = task["context"]["outputs"]["report"]
    sources = [name for name in ("B", "C") if (workspace / f"{name}.txt").is_file()]
    data = json.dumps({"name": "D", "sources": sources}).encode()
    (Path(task["workspace"]) / output["path"]).write_bytes(data)
    submission["result"].update(verdict="pass", summary="Read the confirmed tree and both reports", outputs={
        "report": {"artifact_id": output["artifact_id"], "revision": output["revision"],
                   "digest": "sha256:" + hashlib.sha256(data).hexdigest()},
    })
    if task.get("question_report") == "required":
        submission["answered_questions"] = []
    demo.call("session", "submit", "--file", demo.json_file("checkout-submission.json", submission))
    demo.tick()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", nargs="?", default=shutil.which("prifly"))
    parser.add_argument("--decline", action="store_true", help="Answer no and verify that D remains blocked")
    args = parser.parse_args()
    if not args.binary:
        parser.error("specify the path to the Pri-Fly CLI")
    if os.environ.get("PRIFLY_EPIC_EXAMPLE_DIR"):
        destination = Path(os.environ["PRIFLY_EPIC_EXAMPLE_DIR"]).resolve()
        destination.mkdir()
        run_example(args.binary, destination, args.decline)
    else:
        with tempfile.TemporaryDirectory(prefix="prifly-epic-mr-", dir=scratch_root()) as directory:
            run_example(args.binary, Path(directory), args.decline)
