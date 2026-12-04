"""Resume an accepted review prefix through independent public CLI processes."""
import argparse
import json
from pathlib import Path
import shutil
import subprocess
import sys

EXAMPLE = Path(__file__).resolve().parents[2] / "examples/workflows/owner-attempt"
sys.path.insert(0, str(EXAMPLE))
from demo import Demo, revision


def configure(demo, multiple):
    package = demo.repository / ".prifly/workflows/owner-attempt"
    workflow = package / "workflow.yaml"
    source = workflow.read_text()
    source = source.replace('    result: core:schema/step-result@1.0.0',
                            '    result: core:schema/step-result@2.0.0\n'
                            '    process: core:adapter/local-process@2.0.0')
    source = source.replace('policy/local@3.0.0', 'policy/local@4.0.0')
    source = source.replace('entry: series', 'resumable: {from_outcomes: [rejected]}\nentry: series')
    source = source.replace('max_step_instances: 1, max_control_transitions: 20',
                            'max_step_instances: 5, max_control_transitions: 40')
    source = source.replace('allowed_outcomes: [succeeded, partial, rejected]',
                            'allowed_outcomes: [succeeded, rejected]')
    source = source.replace('required_for: [succeeded, partial]', 'required_for: [succeeded]')
    source = source[:source.index('  stopped:')] + '  error: {kind: finish, outcome: rejected}\n'
    reviewed = "series"
    if multiple:
        reviewed = "series_again"
        source = source.replace('succeeded: done, partial: stopped',
                                'succeeded: series_again, partial: error')
        source += """  series_again:
    kind: call
    workflow_ref: "{{workflow_series}}"
    on: {succeeded: tests, partial: error, rejected: error}
"""
        source = source.replace('$stages.series.', '$stages.series_again.')
        source = source.replace('max_child_depth: 2', 'max_child_depth: 3')
        series = package / "workflows/series.yaml"
        series.write_text(series.read_text().replace("max_child_depth: 1", "max_child_depth: 2"))
        review = package / "workflows/review.yaml"
        leaf = review.with_name("review-leaf.yaml")
        leaf.write_text(review.read_text().replace("example:workflow/review", "example:workflow/review-leaf"))
        owner_body = review.read_text().split("stages:\n")[0]
        owner_body = owner_body.replace("max_control_transitions: 4",
                                        "max_control_transitions: 8, max_child_depth: 1")
        review.write_text(owner_body + """stages:
  review:
    kind: call
    workflow_ref: "{{workflow_review-leaf}}"
    input_bindings: {candidate: $inputs.candidate, previous_report: $inputs.previous_report}
    on: {succeeded: done, partial: revised, rejected: error}
  done:
    kind: finish
    outcome: succeeded
    output_bindings: {candidate: $stages.review.candidate, report: $stages.review.report}
  revised:
    kind: finish
    outcome: partial
    output_bindings: {candidate: $stages.review.candidate, report: $stages.review.report}
  error: {kind: finish, outcome: rejected}
""")
    else:
        source = source.replace('succeeded: done, partial: stopped', 'succeeded: tests, partial: tests')
    source += """  tests:
    kind: step
    step_ref: "{{step_tests}}"
    on: {pass: commit, fail: error, needs_revision: error, no_work: error, blocked: error}
  commit:
    kind: step
    step_ref: "{{step_commit}}"
    on: {pass: publish, fail: error, needs_revision: error, no_work: error, blocked: error}
  publish:
    kind: step
    step_ref: "{{step_publish}}"
    input_bindings: {candidate: $stages.reviewed.candidate, report: $stages.reviewed.report}
    on: {pass: done, fail: error, needs_revision: error, no_work: error, blocked: error}

execution_bindings:
  steps:
    example:step/publish:
      executable: node
      args: [publish.mjs]
      files: {publish.mjs: files/publish.mjs}
      timeout_ms: 30000
      grace_ms: 100
      max_output_bytes: 65536
"""
    workflow.write_text(source.replace('$stages.reviewed.', f'$stages.{reviewed}.'))
    for name, effects in (("tests", "none"), ("commit", "workspace_write")):
        (package / f"steps/{name}.yaml").write_text(f"""authoring: prifly-step/1
id: example:step/{name}
version: 1.0.0
kind: worker
executor: {{adapter_ref: "{{{{assisted}}}}", operation: session}}
instructions_ref: "{{{{context_prepare}}}}"
effects: {{class: {effects}, retry_class: never}}
result_schema_ref: "{{{{result}}}}"
""")
    (package / "steps/publish.yaml").write_text("""authoring: prifly-step/1
id: example:step/publish
version: 1.0.0
kind: worker
inputs:
  candidate: {schema_ref: "{{schema_revision}}", required: true}
  report: {schema_ref: "{{schema_revision}}", required: true}
executor: {adapter_ref: "{{process}}", operation: process}
effects: {class: external_write, retry_class: reconcile_required}
external_write: {system: example-system, operations: [publish], target: example-review}
result_schema_ref: "{{result}}"
""")
    (package / "files").mkdir()
    (package / "files/publish.mjs").write_text("""import { existsSync, readFileSync, writeFileSync } from 'node:fs';
const envelope = JSON.parse(readFileSync(0, 'utf8'));
const context = JSON.parse(readFileSync(process.env.PRIFLY_CONTEXT_FILE, 'utf8'));
const read = port => JSON.parse(readFileSync(context.inputs[port].path, 'utf8'));
const candidate = read('candidate');
const report = read('report');
const workspace = process.env.PRIFLY_REPOSITORY_WORKSPACE;
if (existsSync(workspace + '/uncertain')) process.exit(1);
const ready = existsSync(workspace + '/ready');
if (ready) writeFileSync(workspace + '.published', JSON.stringify({candidate, report}), {flag: 'wx'});
writeFileSync(3, JSON.stringify({
  schema_version: '1', run_id: envelope.run_id, step_instance_id: envelope.step_instance_id,
  attempt_id: envelope.attempt_id, envelope_digest: process.env.PRIFLY_ENVELOPE_DIGEST,
  verdict: ready ? 'pass' : 'blocked', outputs: {}, evidence_refs: [], effect_receipt_refs: [],
  summary: ready ? 'Synthetic publication completed' : 'Local prerequisite missing',
}) + '\\n');
""")
    profile = demo.repository / ".prifly/project.yaml"
    profile.write_text(profile.read_text() + "    workspace: worktree\n")
    demo.cli("project", "local", "set", "--repository", demo.repository, "--allow-executable", f"node={shutil.which('node')}")
    subprocess.run(["git", "-C", demo.repository, "init", "-q", "-b", "main"], check=True)
    subprocess.run(["git", "-C", demo.repository, "add", "."], check=True)
    subprocess.run(["git", "-C", demo.repository, "-c", "user.name=Fixture",
                    "-c", "user.email=fixture@example.invalid", "commit", "-qm", "Fixture"], check=True)


def verify(candidate_binary, source_binary, root, mode):
    demo = Demo(source_binary, root)
    configure(demo, mode == "multiple")
    demo.launch += ("--allow-execution",)
    run = demo.start()
    initial_sha = "1" * 40
    next_sha = "2" * 40
    refs, _ = demo.submit(run, demo.delivery(run), "pass", {
        "candidate": revision(initial_sha, "First candidate"),
        "report": revision(initial_sha, "First report"),
    })
    ledger = demo.pending(run, initial_sha, refs)
    demo.answer(run, ledger, mode != "declined")
    demo.core("run", "drive", run)
    expected_sha = initial_sha
    if mode != "declined":
        if mode in {"multiple", "declined-after-review"}:
            revised_report = revision(next_sha, "Review next candidate")
            refs, _ = demo.submit(run, demo.delivery(run), "needs_revision", {
                "candidate": revision(next_sha, "Next candidate"),
                "report": revised_report,
            })
            repeat = demo.pending(run, next_sha, refs)
            demo.answer(run, repeat, True, request_digest=ledger["pending_request_digest"],
                        problem="invalid_usage")
            demo.answer(run, demo.pending(run, next_sha, refs), mode == "multiple")
            demo.core("run", "drive", run)
            expected_sha = next_sha
        if mode == "declined-after-review":
            expected_report = revised_report
        else:
            expected_report = revision(expected_sha, "Accepted review")
            demo.submit(run, demo.delivery(run), "pass", {"report": expected_report})
    else:
        expected_report = revision(initial_sha, "First report")

    if mode == "multiple":
        expected_sha = "3" * 40
        refs, _ = demo.submit(run, demo.delivery(run), "pass", {
            "candidate": revision(expected_sha, "Third candidate"),
            "report": revision(expected_sha, "Third report"),
        })
        demo.answer(run, demo.pending(run, expected_sha, refs), True)
        demo.core("run", "drive", run)
        expected_report = revision(expected_sha, "Accepted final review")
        demo.submit(run, demo.delivery(run), "pass", {"report": expected_report})

    demo.submit(run, demo.delivery(run), "pass", {})
    task = demo.delivery(run)
    workspace = Path(task["repository_workspace"])
    publication = Path(str(workspace) + ".published")
    if mode == "uncertain":
        (workspace / "uncertain").touch()
    try:
        _, source = demo.submit(run, task, "pass", {})
    except RuntimeError as error:
        source = demo.core("run", "status", run)["run"]
        if mode != "uncertain" or "recovery_required" not in str(error):
            raise AssertionError(source["diagnostics"]) from error
    assert not publication.exists()
    original_ledger = demo.core("run", "decisions", run)
    demo.binary = candidate_binary
    continuing = ("project", "continue", *demo.launch, "--source-run", run)
    if mode == "uncertain":
        assert source["status"] == "uncertain", source["diagnostics"]
        demo.core(*continuing, "--prepare", problem="recover_source_unsettled")
        print("uncertain: continuation refused before publication", flush=True)
        return
    assert source["status"] == "completed" and source["outcome"] == "rejected", source
    blocked, = (attempt for attempt in source["attempts"].values()
                if source["activations"][attempt["stage_activation_id"]]["stage_id"] == "publish")
    assert blocked["process_outcome"]["exit_code"] == 0 and blocked["accepted"]["verdict"] == "blocked"
    assert not blocked["accepted"]["outputs"] and not blocked["accepted"]["effect_receipt_refs"]
    (workspace / "ready").touch()
    prepared = demo.core(*continuing, "--prepare")
    recovery = prepared["recovery"]
    assert recovery["frontier_stage_id"] == "publish" and recovery["frontier_action"] == "execute", recovery
    assert {"series", "consent", "tests", "commit"} <= {entry["stage_id"] for entry in recovery["reused"]}
    reviews = [entry for entry in recovery["reused"] if entry["stage_id"] == "review" and entry["kind"] == "step"]
    assert [entry["source_attempt_id"] for entry in reviews] == [
        record["authorized_attempt_id"] for record in original_ledger["records"] if record["value"]
    ], (reviews, original_ledger)
    controllers = [entry for entry in recovery["reused"] if entry["stage_id"] == "consent"]
    assert len(controllers) == (2 if mode == "multiple" else 1), controllers
    expected_ports = {"candidate", "report"} if mode != "declined" else set()
    if mode in {"declined", "declined-after-review"}:
        expected_ports.update({"owner_target", "owner_report"})
    for controller in controllers:
        assert set(controller["output_refs"]) == expected_ports, controller
    assert set(recovery["root_output_refs"]["series"]) == {"candidate", "report"}
    demo.core(*continuing, "--expected-launch-digest", "sha256:stale",
              problem="project_start_stale_launch")
    assert not publication.exists()
    resumed = demo.core(*continuing, "--expected-launch-digest", prepared["review_digest"])["run_id"]
    state = demo.core("run", "drive", resumed)["run"]
    assert state["outcome"] == "succeeded", state["diagnostics"]
    assert {stage["stage_id"] for stage in state["activations"].values()} == {"publish", "done"}
    assert len(state["attempts"]) == 1
    assert not demo.core("run", "decisions", resumed)["records"]
    assert demo.core("run", "decisions", run) == original_ledger
    published = json.loads(publication.read_text())
    assert published["candidate"]["revision"] == expected_sha and published["report"] == expected_report
    print(f"{mode}: carried {len(reviews)} reviews and ran only publication", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=Path, required=True)
    parser.add_argument("--source-binary", type=Path)
    modes = ("single", "multiple", "declined", "declined-after-review", "uncertain")
    parser.add_argument("--mode", choices=modes, action="append")
    args = parser.parse_args()
    candidate = args.binary.resolve(strict=True)
    source = args.source_binary.resolve(strict=True) if args.source_binary else candidate
    root = Path.cwd()
    for mode in args.mode or modes:
        case = root / mode
        case.mkdir()
        verify(candidate, source, case, mode)
