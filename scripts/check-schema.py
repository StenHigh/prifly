#!/usr/bin/env python3
"""Check/generate embedded and distributed public DTO bundles; preserve F1/v1."""
import argparse
import hashlib
import os
from pathlib import Path
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
IMMUTABLE = {
    "foundation": "4fda82e5908602a8df274a23981884682c38fb08bc465d8cc9a1dd27af3d9c42",
    "core": "573e440951b857afc6b22e4b77a4c0db08a1a252bd9e8007b5bde300cff06441",
    "choice": "7fcacd3aa4719606b3f7ec0d1395b20feabdd393f22f013e48178a13f38f9cd8",
    "invocations": "ff73ea6801148b60e077b20093b904b465ca298c3b233c106375ae2194654864",
    "repeats": "50102a1139609120e763cb614ee86ea67843c0d5d1550f7193b3bae4055f0c06",
}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--go", default=str(ROOT / ".tools/go/bin/go"))
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    # One build, then one exec per bundle. `go run` per bundle rebuilt the
    # dependency graph twenty-eight times for twenty-eight identical binaries,
    # and the gate paid for it on every run.
    with tempfile.TemporaryDirectory() as workspace:
        generator = os.path.join(workspace, "schema-gen")
        subprocess.check_call([args.go, "build", "-o", generator, "./cmd/schema-gen"], cwd=ROOT)
        check(args, generator)


def check(args, generator):
    for profile, options, paths in (
        ("light", ["--light"], ("internal/runtime/light.schema.json", "schemas/core/light.schema.json")),
        ("storage-budget-status", ["--storage-budget-status"], ("internal/runtime/storage-budget-status.schema.json", "schemas/core/storage-budget-status.schema.json")),
        ("run-retirement", ["--run-retirement"], ("internal/runtime/run-retirement.schema.json", "schemas/core/run-retirement.schema.json")),
        ("storage-budget-review", ["--storage-budget-review"], ("internal/runtime/storage-budget-review.schema.json", "schemas/core/storage-budget-review.schema.json")),
        ("storage-budget-result", ["--storage-budget-result"], ("internal/runtime/storage-budget-result.schema.json", "schemas/core/storage-budget-result.schema.json")),
        ("authority-storage-budget", ["--authority-storage-budget"], ("internal/runtime/authority-storage-budget.schema.json", "schemas/core/authority-storage-budget.schema.json")),
        ("claim-ownership", ["--claim-ownership"], ("internal/runtime/claim-ownership.schema.json", "schemas/core/claim-ownership.schema.json")),
        ("foundation", [], ("internal/runtime/public.schema.json", "schemas/foundation/public.schema.json")),
        ("core", ["--core"], ("internal/runtime/core-public.schema.json", "schemas/core/public.schema.json")),
        ("choice", ["--choice"], ("internal/runtime/choice-decision.schema.json", "schemas/core/choice-decision.schema.json")),
        ("invocations", ["--invocations"], ("internal/runtime/invocations.schema.json", "schemas/core/invocations.schema.json")),
        ("repeats", ["--repeats"], ("internal/runtime/repeats.schema.json", "schemas/core/repeats.schema.json")),
        ("contexts", ["--contexts"], ("internal/runtime/contexts.schema.json", "schemas/core/contexts.schema.json")),
        ("sessions", ["--sessions"], ("internal/runtime/sessions.schema.json", "schemas/core/sessions.schema.json")),
        ("waivers", ["--waivers"], ("internal/runtime/waivers.schema.json", "schemas/core/waivers.schema.json")),
        ("parallel", ["--parallel"], ("internal/runtime/parallel.schema.json", "schemas/core/parallel.schema.json")),
        ("map", ["--map"], ("internal/runtime/map.schema.json", "schemas/core/map.schema.json")),
        ("wait", ["--wait"], ("internal/runtime/wait.schema.json", "schemas/core/wait.schema.json")),
        ("guard", ["--guard"], ("internal/runtime/guards.schema.json", "schemas/core/guards.schema.json")),
        ("reported-cost", ["--reported-cost"], ("internal/runtime/reported-cost.schema.json", "schemas/core/reported-cost.schema.json")),
        ("artifact-publication", ["--artifact-publication"], ("internal/runtime/artifact-publication.schema.json", "schemas/core/artifact-publication.schema.json")),
        ("artifact-closure", ["--artifact-closure"], ("internal/runtime/artifact-closure.schema.json", "schemas/core/artifact-closure.schema.json")),
        ("publication-subscription", ["--publication-subscription"], ("internal/runtime/publication-subscription.schema.json", "schemas/core/publication-subscription.schema.json")),
        ("publication-checks", ["--publication-checks"], ("internal/runtime/publication-checks.schema.json", "schemas/core/publication-checks.schema.json")),
        ("publication-new-only", ["--publication-new-only"], ("internal/runtime/publication-new-only.schema.json", "schemas/core/publication-new-only.schema.json")),
		("publication-failure", ["--publication-failure"], ("internal/runtime/publication-failure.schema.json", "schemas/core/publication-failure.schema.json")),
		("action-intent", ["--action-intent"], ("internal/runtime/action-intent.schema.json", "schemas/core/action-intent.schema.json")),
		("action-admission", ["--action-admission"], ("internal/runtime/action-admission.schema.json", "schemas/core/action-admission.schema.json")),
		("action-grant-admission", ["--action-grant-admission"], ("internal/runtime/action-grant-admission.schema.json", "schemas/core/action-grant-admission.schema.json")),
		("action-delivery", ["--action-delivery"], ("internal/runtime/action-delivery.schema.json", "schemas/core/action-delivery.schema.json")),
		("fork", ["--fork"], ("internal/runtime/fork.schema.json", "schemas/core/fork.schema.json")),
		("workspace", ["--workspace"], ("internal/runtime/workspace.schema.json", "schemas/core/workspace.schema.json")),
		("workspace-tree", ["--workspace-tree"], ("internal/runtime/workspace-tree.schema.json", "schemas/core/workspace-tree.schema.json")),
		("decision-state", ["--decision-state"], ("internal/runtime/decision-state.schema.json", "schemas/core/decision-state.schema.json")),
		("neutral-start", ["--neutral-start"], ("internal/runtime/neutral-start.schema.json", "schemas/core/neutral-start.schema.json")),
		("timed-session", ["--timed-session"], ("internal/runtime/timed-session.schema.json", "schemas/core/timed-session.schema.json")),
		("routed-session", ["--routed-session"], ("internal/runtime/routed-session.schema.json", "schemas/core/routed-session.schema.json")),
		("effects-session", ["--effects-session"], ("internal/runtime/effects-session.schema.json", "schemas/core/effects-session.schema.json")),
		("materialized-session", ["--materialized-session"], ("internal/runtime/materialized-session.schema.json", "schemas/core/materialized-session.schema.json")),
		("stage-work", ["--stage-work"], ("internal/runtime/stage-work.schema.json", "schemas/core/stage-work.schema.json")),
		("environment-source", ["--environment-source"], ("internal/runtime/environment-source.schema.json", "schemas/core/environment-source.schema.json")),
		("program-environment", ["--program-environment"], ("internal/runtime/program-environment.schema.json", "schemas/core/program-environment.schema.json")),
		("model-profile", ["--model-profile"], ("internal/runtime/model-profile.schema.json", "schemas/core/model-profile.schema.json")),
		("profile-translation", ["--profile-translation"], ("internal/runtime/profile-translation.schema.json", "schemas/core/profile-translation.schema.json")),
		("project-title", ["--project-title"], ("internal/runtime/project-title.schema.json", "schemas/core/project-title.schema.json")),
		("run-finish", ["--run-finish"], ("internal/runtime/run-finish.schema.json", "schemas/core/run-finish.schema.json")),
		("external-write", ["--external-write"], ("internal/runtime/external-write.schema.json", "schemas/core/external-write.schema.json")),
		("continuation", ["--continuation"], ("internal/runtime/continuation.schema.json", "schemas/core/continuation.schema.json")),
		("questions", ["--questions"], ("internal/runtime/questions.schema.json", "schemas/core/questions.schema.json")),
		("resources", ["--resources"], ("internal/runtime/resources.schema.json", "schemas/core/resources.schema.json")),
		("live-output", ["--live-output"], ("internal/runtime/live-output.schema.json", "schemas/core/live-output.schema.json")),
        ("project-owned-naming", ["--project-owned-naming"], ("internal/runtime/project-owned-naming.schema.json", "schemas/core/project-owned-naming.schema.json")),
        ("worktree-naming", ["--worktree-naming"], ("internal/runtime/worktree-naming.schema.json", "schemas/core/worktree-naming.schema.json")),
        ("workflow-composition", ["--workflow-composition"], ("internal/runtime/workflow-composition.schema.json", "schemas/core/workflow-composition.schema.json")),
        ("workflow-composition-points", ["--workflow-composition-points"], ("internal/runtime/workflow-composition-points.schema.json", "schemas/core/workflow-composition-points.schema.json")),
        ("launch-schema-migration", ["--launch-schema-migration"], ("internal/runtime/launch-schema-migration.schema.json", "schemas/core/launch-schema-migration.schema.json")),
        ("epic-orchestration", ["--epic-orchestration"], ("internal/runtime/epic-orchestration.schema.json", "schemas/core/epic-orchestration.schema.json")),
        ("epic-command-v2", ["--epic-command-v2"], ("internal/runtime/epic-command-v2.schema.json", "schemas/core/epic-command-v2.schema.json")),
        ("epic-parallelism", ["--epic-parallelism"], ("internal/runtime/epic-parallelism.schema.json", "schemas/core/epic-parallelism.schema.json")),
        ("epic-names", ["--epic-names"], ("internal/runtime/epic-names.schema.json", "schemas/core/epic-names.schema.json")),
        ("project-schema-migration", ["--project-schema-migration"], ("internal/runtime/project-schema-migration.schema.json", "schemas/core/project-schema-migration.schema.json")),
        ("owner-attempt", ["--owner-attempt"], ("internal/runtime/owner-attempt.schema.json", "schemas/core/owner-attempt.schema.json")),
        ("test-offload", ["--test-offload"], ("internal/runtime/test-offload.schema.json", "schemas/core/test-offload.schema.json")),
        ("schema-migration", ["--schema-migration"], ("internal/runtime/schema-migration.schema.json", "schemas/core/schema-migration.schema.json")),
        ("task-queue", ["--task-queue"], ("internal/runtime/task-queue.schema.json", "schemas/core/task-queue.schema.json")),
        ("project-task-queue", ["--project-task-queue"], ("schemas/core/project-task-queue.schema.json",)),
        ("project-task-queue-read", ["--project-task-queue-read"], ("schemas/core/project-task-queue-read.schema.json",)),
        ("project-queue-task", ["--project-queue-task"], ("schemas/core/project-queue-task.schema.json",)),

		("next-handoff", ["--next-handoff"], ("internal/runtime/next-handoff.schema.json", "schemas/core/next-handoff.schema.json")),
		("next-awaiting-host", ["--awaiting-host"], ("internal/runtime/next-awaiting-host.schema.json", "schemas/core/next-awaiting-host.schema.json")),
		("recovery", ["--recovery"], ("internal/runtime/recovery.schema.json", "schemas/core/recovery.schema.json")),
		("run-start-v2", ["--run-start-v2"], ("schemas/core/run-start-v2.schema.json",)),
		("package-manifest-v2", ["--package-manifest-v2"], ("schemas/core/package-manifest-v2.schema.json",)),
		("execution-bindings", ["--execution-bindings"], ("schemas/core/execution-bindings.schema.json",)),
		("execution-bindings-v2", ["--execution-bindings-v2"], ("schemas/core/execution-bindings-v2.schema.json",)),
		("execution-bindings-v3", ["--execution-bindings-v3"], ("schemas/core/execution-bindings-v3.schema.json",)),
        ("artifact-attachments", ["--artifact-attachments"], ("schemas/core/attachments.schema.json",)),
		("program-progress", ["--program-progress"], ("schemas/core/program-progress.schema.json",)),
		("run-decisions", ["--run-decisions"], ("internal/runtime/run-decisions.schema.json", "schemas/core/run-decisions.schema.json")),
        ("step-definition-v3", ["--step-definition-v3"], ("schemas/core/step-definition-v3.schema.json",)),
        ("step-definition-v4", ["--step-definition-v4"], ("schemas/core/step-definition-v4.schema.json",)),
		("step-definition-v5", ["--step-definition-v5"], ("schemas/core/step-definition-v5.schema.json",)),
		("step-definition-v6", ["--step-definition-v6"], ("schemas/core/step-definition-v6.schema.json",)),
		("step-definition-v7", ["--step-definition-v7"], ("schemas/core/step-definition-v7.schema.json",)),
		("step-definition-v8", ["--step-definition-v8"], ("schemas/core/step-definition-v8.schema.json",)),
		("step-definition-v10", ["--step-definition-v10"], ("schemas/core/step-definition-v10.schema.json",)),
		("step-definition-v12", ["--step-definition-v12"], ("schemas/core/step-definition-v12.schema.json",)),
        ("workflow-revision-v3", ["--workflow-revision-v3"], ("schemas/core/workflow-revision-v3.schema.json",)),
        ("workflow-revision-v4", ["--workflow-revision-v4"], ("schemas/core/workflow-revision-v4.schema.json",)),
		("workflow-revision-v5", ["--workflow-revision-v5"], ("schemas/core/workflow-revision-v5.schema.json",)),
		("workflow-revision-v6", ["--workflow-revision-v6"], ("schemas/core/workflow-revision-v6.schema.json",)),
		("workflow-revision-v7", ["--workflow-revision-v7"], ("schemas/core/workflow-revision-v7.schema.json",)),
		("workflow-revision-v8", ["--workflow-revision-v8"], ("schemas/core/workflow-revision-v8.schema.json",)),
		("workflow-revision-v9", ["--workflow-revision-v9"], ("schemas/core/workflow-revision-v9.schema.json",)),
		("workflow-revision-v10", ["--workflow-revision-v10"], ("schemas/core/workflow-revision-v10.schema.json",)),
        ("choice-decision-v2", ["--choice-decision-v2"], ("internal/runtime/choice-decision-v2.schema.json", "schemas/core/choice-decision-v2.schema.json")),
        ("publication-source", ["--publication-source"], ("schemas/core/publication-source-v1.schema.json",)),
        ("publication-source-v2", ["--publication-source-v2"], ("schemas/core/publication-source-v2.schema.json",)),
        ("publication-source-v3", ["--publication-source-v3"], ("schemas/core/publication-source-v3.schema.json",)),
        ("publication-source-v4", ["--publication-source-v4"], ("schemas/core/publication-source-v4.schema.json",)),
		("publication-source-v5", ["--publication-source-v5"], ("schemas/core/publication-source-v5.schema.json",)),
		("publication-source-v6", ["--publication-source-v6"], ("schemas/core/publication-source-v6.schema.json",)),
		("publication-source-v7", ["--publication-source-v7"], ("schemas/core/publication-source-v7.schema.json",)),
		("publication-source-v8", ["--publication-source-v8"], ("schemas/core/publication-source-v8.schema.json",)),
    ):
        content = subprocess.check_output([generator, *options], cwd=ROOT)
        if profile in IMMUTABLE and hashlib.sha256(content).hexdigest() != IMMUTABLE[profile]:
            raise SystemExit(f"Immutable {profile} schema hash changed; version the new contract separately")
        for path in paths:
            target = ROOT / path
            if profile in IMMUTABLE and target.read_bytes() != content:
                raise SystemExit(f"Immutable {profile} schema drift: {path}; version the new contract separately")
            if args.write:
                target.parent.mkdir(parents=True, exist_ok=True)
                with tempfile.NamedTemporaryFile(dir=target.parent, delete=False) as output:
                    output.write(content)
                    output.flush()
                    os.fsync(output.fileno())
                    temporary = output.name
                os.replace(temporary, target)
            elif not target.exists() or target.read_bytes() != content:
                raise SystemExit(f"Schema drift: {path}; run make schemas")
        print(f"{profile} public schemas match: {len(content)} bytes, sha256:{hashlib.sha256(content).hexdigest()}")


if __name__ == "__main__":
    main()
