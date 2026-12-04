"""Prepare an epic with a bound question and a question in a resumed Run."""
import json
from pathlib import Path
import sys

EXAMPLE = Path(__file__).resolve().parents[2] / "examples/workflows/epic-merge-request"
sys.path.insert(0, str(EXAMPLE))
from bind_run import install_publication, submit, take
from demo import HERE, git, prepare_repository, shared


def request(demo, run):
    task = take(demo, run)
    demo.call("run", "decision", run, "request", "--attempt", task["attempt_id"],
              "--envelope-digest", task["envelope_digest"], "--decision", "review_repaired_commit",
              "--expected-run-version", task["run_version"], "--yield-execution")


def prepare_answers(binary, target):
    directory = target / "answers"
    directory.mkdir()
    demo = shared.Demo(binary, directory)
    prepare_repository(demo)
    install_publication(demo)
    package = demo.project / ".prifly/workflows/publication"
    decision = (HERE / "review/decisions/continue.yaml").read_text()
    decision = decision.replace("continue_review", "review_repaired_commit")
    decision = decision.replace('value: "yes"', "value: true").replace('value: "no"', "value: false")
    (package / "decisions").mkdir()
    (package / "decisions/review.yaml").write_text(decision)
    workflow = package / "workflow.yaml"
    workflow.write_text(workflow.read_text().replace(
        'schema_version: "8"', 'schema_version: "8"\ndecision_catalog:\n  - .prifly/workflows/publication/decisions/review.yaml'))
    # The fixture only needs an assisted stage that can release execution
    # while waiting. It does not run a publication or write to a remote.
    publish = package / "steps/publish.yaml"
    step = publish.read_text()
    left, right = step.index("effects:"), step.index("result_schema_ref:")
    publish.write_text(step[:left] + "effects: {class: none, retry_class: never}\n" + step[right:])
    contract = demo.result_schema("publication", "example:workflow/epic-publication")

    def descriptor(task_id):
        task = shared.task_descriptor(contract, task_id)
        task["launches"] = ["publication"]
        return task

    demo.open([descriptor("A"), descriptor("B")])
    demo.tick()
    original = demo.launch("A")
    demo.tick()
    bound = demo.launch("B")["run_id"]
    request(demo, bound)
    source = original["run_id"]
    submit(demo, take(demo, source), "pass", {"name": "checks-accepted"})
    workspace = Path(original["workspace_path"])
    (workspace / "feature.txt").write_text("Reviewed change\n")
    git(workspace, "add", "feature.txt")
    git(workspace, "commit", "-m", "Reviewed change")
    commit = git(workspace, "rev-parse", "HEAD")
    submit(demo, take(demo, source), "pass", {"name": "commit", "sources": [commit]})
    submit(demo, take(demo, source), "blocked")
    assert demo.task("A")["status"] == "waiting_retry"
    assert demo.task("B")["status"] == "waiting_human"

    args = ("--source-run", source, "--launch", "publication", "--host", "codex-cli")
    prepared = demo.call("project", "continue", "--prepare", *args, project=True)
    continuation = demo.call("project", "continue", *args, "--expected-launch-digest", prepared["review_digest"],
                             "--allow-execution", project=True)["run_id"]
    request(demo, continuation)
    (target / "answer-fixtures.json").write_text(json.dumps({
        "project": str(demo.project), "authority": str(demo.state), "epic": demo.run_id,
        "source_run": source, "continuation": continuation, "bound": bound,
    }))
