"""Exercise the recorded decision through independent public CLI processes."""

import argparse
import hashlib
import json
from pathlib import Path
import shutil
import subprocess

from fixture_environment import cli_environment


EXAMPLE = Path(__file__).resolve().parents[2] / "examples/workflows/decision-choice"


def digest(value):
    # All keys, strings and numbers in this fixture have the same JSON and JCS encoding.
    data = json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode()
    return "sha256:" + hashlib.sha256(data).hexdigest()


def verify(binary, target):
    repository = target / "repository"
    authority = target / "authority"
    repository.mkdir(parents=True)

    env = cli_environment()

    def cli(*args, fail=None):
        p = subprocess.run([binary, "--json", *map(str, args)], env=env, capture_output=True, text=True, timeout=60)
        if fail:
            assert p.returncode and fail in p.stderr, (args, p.returncode, p.stderr)
            return
        assert p.returncode == 0, (args, p.stderr)
        return json.loads(p.stdout)

    def core(*args):
        return cli("--project", authority, *args)

    cli("project", "init", "--repository", repository, "--state-root", authority, "--host", "codex-app")
    package = repository / ".prifly/workflows/decision-choice"
    shutil.copytree(EXAMPLE, package)
    shutil.copyfile(EXAMPLE / "project.yaml", repository / ".prifly/project.yaml")
    compile_args = ["project", "compile", "--repository", repository, "--package", "decision-choice", "--output", target / "compiled"]
    workflow = package / "workflows/guarded.yaml"
    source = workflow.read_text()
    workflow.write_text(source.replace("$decisions.prepare.allow", "$decisions.prepare.undeclared"))
    cli(*compile_args, fail="unknown_decision")
    workflow.write_text(source)
    definition = package / "decisions/allow.yaml"
    runtime_definition = definition.read_text()
    definition.write_text(runtime_definition.replace("phase: runtime", "phase: preflight"))
    cli(*compile_args, fail="unknown_decision")
    definition.write_text(runtime_definition)
    workflow.write_text('schema_version: "8"\n' + source)
    cli(*compile_args, fail="schema")
    workflow.write_text(source)
    # Each start compiles and seals the valid graph. Each command reopens the authority.
    for name, answers, route in (
        ("missing", [], "on_unknown"), ("deny", [False], "default"),
        ("allow", [True], "branch"), ("replace", [True, False], "default"),
        ("resume", [True], "branch"),
    ):
        if name == "resume":
            # Place one neutral root step after the child. Resume can reuse the
            # complete child and start again at this independently named step.
            root_workflow = package / "workflow.yaml"
            root_source = root_workflow.read_text().replace("max_step_instances: 2", "max_step_instances: 3")
            root_source = root_source.replace("entry: guarded", "resumable: {from_outcomes: [succeeded]}\nentry: guarded")
            root_source = root_source.replace("succeeded: done", "succeeded: acknowledge")
            root_source += """  acknowledge:
    kind: step
    step_ref: "{{step_perform}}"
    on: {pass: done, fail: stop, needs_revision: stop, no_work: stop}
    impossible_verdicts: [blocked]
"""
            root_workflow.write_text(root_source)
        started = cli("project", "start", "--repository", repository, "--launch", "decision-choice",
                      "--host", "codex-app", "--allow-execution")
        run = started["run"]["run"]["id"]

        def delivery():
            task = core("session", "task", "--run", run)
            if task.get("take_command"):
                core("session", "take", "--run", run, "--attempt", task["attempt_id"])
                task = core("session", "task", "--run", run)
            return task

        def events():
            return core("run", "events", run, "--limit", 1000)["view"]["events"]

        task = delivery()
        attempt = task["attempt_id"]
        for answer in answers:
            core("run", "decision", run, "request", "--attempt", attempt,
                 "--envelope-digest", task["envelope_digest"], "--decision", "allow",
                 "--expected-run-version", task["run_version"])
            ledger = core("run", "decisions", run)
            assert core("run", "next", run)["action"] == "waiting_decision"
            assert not any(e["type"] == "stage.choice_decided" for e in events())
            core("run", "decision", run, "answer", "--decision", "allow",
                 "--expected-run-version", ledger["run_version"], "--request-digest", ledger["pending_request_digest"],
                 "--value", json.dumps(answer))
            task = delivery()
            assert task["attempt_id"] == attempt

        def report(task, outputs, decisions):
            submission = core("session", "submit", "--template", "--run", run, "--attempt", task["attempt_id"])
            if task.get("question_report") == "required":
                submission["answered_questions"] = [
                    {"question": "Allow the second step?", "answer": json.dumps(answer), "basis": "decision", "decision_id": "allow"}
                    for answer in decisions
                ]
            submission["result"].update(verdict="pass", summary="Neutral fixture step completed", outputs=outputs)
            path = target / "submission.json"
            path.write_text(json.dumps(submission))
            core("session", "submit", "--file", path)
            return core("run", "drive", run)["run"]

        slot = task["context"]["outputs"]["allow"]
        output = Path(task["workspace"]) / slot["path"]
        output.write_text("true")
        state = report(task, {"allow": {"artifact_id": slot["artifact_id"], "revision": slot["revision"], "digest": digest(True)}}, answers)
        if route == "branch":
            assert len(state["attempts"]) == 2, state["status"]
            second = delivery()
            assert second["attempt_id"] != attempt
            state = report(second, {}, [])
            if name == "resume":
                state = report(delivery(), {}, [])
        else:
            assert len(state["attempts"]) == 1
            assert all(a["stage_id"] != "perform" for a in state["activations"].values())
        assert state["status"] == "completed"
        assert state["outcome"] == ("succeeded" if route == "branch" else "rejected")

        def choice():
            [selected] = [e["data"] for e in events() if e["type"] == "stage.choice_decided"]
            return selected

        selected = choice()
        assert selected["schema_version"] == "choice-decision/2" and selected["route"] == route
        assert selected["workflow_invocation_id"] != state["root_workflow_invocation_id"]
        [field] = selected["inputs"]
        assert field["field_ref"] == {"from": "runtime_decision", "port": "allow", "stage_id": "prepare"}
        assert "source_ref" not in field
        proof = field["decision"]
        assert proof["attempt_id"] == attempt and proof["catalog_digest"] == task["decision_sheet"]["catalog_digest"]
        assert field["producer_activation_id"] == state["attempts"][attempt]["stage_activation_id"]
        if answers:
            records = core("run", "decisions", run)["records"]
            record = records[proof["record_number"] - 1]
            assert record["definition_id"] == "allow" and record["value"] is answers[-1]
            assert proof["definition_digest"] == record["definition_digest"]
            assert proof["record_digest"] == digest(record) and proof["status"] == "answered"
        else:
            assert field["availability"] == "absent" and "record_number" not in proof
        if name == "allow":
            # ForkCommand cannot bind a catalogue. Even a trusted target must
            # be refused before reading the brief or creating a new Run.
            version = core("run", "decisions", run)["run_version"]
            fork = {"schema_version": "1", "run_id": run, "command_id": "command:decision-fork",
                    "expected_run_version": version, "payload": {"workflow_ref": state["workflow_ref"],
                    "brief_ref": {"artifact_id": slot["artifact_id"], "revision": slot["revision"], "digest": digest(True)},
                    "inputs": {}, "reuse_refs": [], "reason": "Check catalogue binding"}}
            request = target / "fork.json"
            request.write_text(json.dumps(fork))
            cli("--project", authority, "run", "fork", "--file", request, fail="unknown_decision")
        if name == "resume":
            args = ["--repository", repository, "--launch", "decision-choice", "--host", "codex-app",
                    "--source-run", run, "--allow-execution"]
            review = cli("project", "continue", "--prepare", *args)
            resumed = cli("project", "continue", *args, "--expected-launch-digest", review["review_digest"])["run"]["run"]
            provenance = resumed["recovery"]
            assert provenance["source_run_id"] == run
            [reused] = [r for r in provenance["reused"] if r["kind"] == "choice"]
            assert reused["source_stage_activation_id"] == selected["stage_activation_id"]
            assert reused["source_workflow_invocation_id"] == selected["workflow_invocation_id"]
            activation_events = [e for e in events() if e["seq"] == reused["source_event_sequence"]]
            assert len(activation_events) == 1 and activation_events[0]["type"] == "stage.activated"
            assert not core("run", "decisions", resumed["id"])["records"]
            assert len(resumed["attempts"]) == 1 and choice()["inputs"][0]["decision"] == proof
            # Finish the fresh handoff in the resumed Run.
            original = run
            run = resumed["id"]
            assert report(delivery(), {}, [])["outcome"] == "succeeded"
            run = original
        core("doctor")
        assert choice() == selected
        print(f"{name}: route={route}, attempts={len(state['attempts'])}, reopened evidence verified", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, type=Path)
    parser.add_argument("--target", required=True, type=Path)
    args = parser.parse_args()
    verify(args.binary.resolve(), args.target.resolve())
