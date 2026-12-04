package main

import "strings"

// Historical templates remain frozen in project.go. This entry point loads
// only the shared host protocol; uncommon procedures live in delivered pages.
func projectRunnerSkill(host projectHost) string {
	return strings.NewReplacer(
		"Start and host one declared Pri-Fly project workflow.", "Start a declared Pri-Fly launch, host an existing Run, or work in a bound epic task chat.",
		"## Local handbook", projectRunnerRunRouting+"## Local handbook",
		"List declared launches", projectRunnerEpicLaunchInstructions+"List declared launches",
		"answer only an unanswered pending question with pending_request_digest and its\ncurrent version. A saved answer is not resumed work: drive, next, then fresh task.", projectRunnerEpicAnswerInstructions,
	).Replace(projectRunnerSkillBeforeEpicRouting(host))
}

const projectRunnerRunRouting = `## Choose the Run

1. To host an existing Run outside an epic handoff, start with run next RUN_ID
   and follow section 2. For an explicit request to continue or recover into a
   new Run, follow section 1.
2. In a bound epic task chat, read [launch and binding](references/manual/epics.md#epic-task-launch).
   Use the handed coordinator Run ID, task ID, chat ID and host. Read
   project epic show --repository DIR --run COORDINATOR --json. Match the
   authority, host, task and current state.chat.id. If the binding differs,
   stop and report the mismatch.
3. If state.run_id is set, use that Run in section 2. Check it against any
   handed Run ID. Wait for the epic host when the task is waiting for a
   resource or epic capacity. For a task without a Run, enter section 1 only
   when the task status is choosing_workflow. Follow
   [epic recovery](references/manual/epics.md#epic-recovery) for a missing
   input, a paused task or an unsettled launch.

`

const projectRunnerEpicLaunchInstructions = `For an epic task, recheck the binding and state with epic show after updates.
If the task already has a Run, follow section 2 with that ID. Otherwise choose
only from the task's definition.launches. Core binds the plan's declared inputs.
If a required input is missing or no launch is compatible, follow
[wait-launch](references/manual/epics.md#epic-recovery).
Use --epic-run COORDINATOR --epic-task TASK --epic-chat CHAT and the bound
--host in both prepare and start. Use a stable --command-id for start and
its exact reviewed digest. After a lost reply, read epic show before retrying.
Reconcile an unknown launch through the epic guide.

`

const projectRunnerEpicAnswerInstructions = `answer only an unanswered pending question with pending_request_digest and its
current version.
For a bound epic Run, or on epic_answer_source_required, follow
[answer in the bound chat or Full](references/manual/epics.md#epic-task-answer).
The epic host verifies delivery. Check the ledger and wait for the next handoff.
For an ordinary Run, a saved answer is followed by drive, next, then fresh task.`

func projectRunnerSkillBeforeEpicRouting(host projectHost) string {
	return strings.Replace(projectRunnerSkillBeforeNamedTake(host), "When take_command is present, run it once before work and re-read task for", "When take_command is present, append --host "+host.ID+" and run it once before work. Re-read task for", 1)
}

func projectRunnerSkillBeforeNamedTake(host projectHost) string {
	return strings.Replace(projectRunnerSkillBeforeAttachments(host), "## Local handbook", projectRunnerAttachmentInstructions+"## Local handbook", 1)
}

const projectRunnerAttachmentInstructions = `When work produces a screenshot, recording, report or URL for an artifact,
use session attach --file COMMAND.json before submitting. See the attachment
command in references/manual/artifacts.md. Copy a local file into the handed
attempt workspace and name its relative path. Use the exact input ref or the
declared output port. The task text need not contain a link.

`

func projectRunnerSkillBeforeAttachments(host projectHost) string {
	const nextRule = "Never send a raw native question"
	return strings.Replace(projectRunnerSkillBeforeOwnerAttempts(host), nextRule, projectRunnerOwnerAttemptInstructions+nextRule, 1)
}

const projectRunnerOwnerAttemptInstructions = `For a controller request (decision-request/3), show owner_target.action_ref,
target_ref, report_ref and target_label when present. After an interrupted reply,
read the exact ledger entry. An answered entry needs no second submission.
A fresh target requires a fresh answer and its own pending request digest.
`

func projectRunnerSkillBeforeOwnerAttempts(host projectHost) string {
	return strings.NewReplacer("{{host}}", host.ID, "{{question_tool}}", questionToolForRunner(host)).Replace(projectRunnerHandbookSkill)
}

func questionToolForRunner(host projectHost) string {
	if host.ID == "claude-code" {
		return "AskUserQuestion"
	}
	return "request_user_input, otherwise request_user_input_async"
}

const projectRunnerHandbookSkill = `---
name: prifly-run
description: Start and host one declared Pri-Fly project workflow.
---

# Pri-Fly project host

Host one declared launch. Follow its inputs, ready tasks, permitted effects,
decisions and outputs. Do not add process stages. Read PROJECT.md beside this
file first when present: its project rules win without widening engine effects.
Runner update replaces SKILL.md and supplied references, never PROJECT.md or
author-owned files.
Read .prifly/local.yaml as YAML data. Use its exact prifly_executable as
PRIFLY_BIN and authority_root for every authority command: --project DIR.
Never edit authority state by hand.

## Local handbook

Read [the task index](references/manual/index.md) to locate an unfamiliar
operation. For an ordinary existing Attempt, follow section 2 below directly;
do not also read hosting in full. Look up only the heading or exact field you
need when the task requires details. Do not load the whole handbook or page. Prefer it and public help/schema/capabilities
before searching Pri-Fly source. Target-project source remains available when
the task requires it. For a documentation gap, report the actual version and
Problem code; do not invent a command or a safe bypass.

| Operation | Read when needed |
|---|---|
| Install, update binary/workflows/runner | [installation](references/manual/installation.md) |
| Launch choice, typed inputs, prepare/start | [launch](references/manual/launch.md) |
| Task/take/outputs/report/model profile | [hosting](references/manual/hosting.md) |
| Runtime decisions, yield, answered questions | [decisions](references/manual/decisions.md) |
| Continue/resume/reopen/recover/unknown effects | [recovery](references/manual/recovery.md) |
| Claims, worktree/checkout, workspace trees | [workspace](references/manual/workspace.md) |
| YAML, extensions, composition | [authoring](references/manual/authoring.md) |
| Ref, schema, packages, artifacts | [artifacts](references/manual/artifacts.md) |
| Stops/receipts/approvals/grants | [control](references/manual/control.md) |
| Monitor/Light/events/timing/progress/output | [observability](references/manual/observability.md) |
| Queue/resources/storage | [operations](references/manual/operations.md) |
| Refusal | [troubleshooting](references/manual/troubleshooting.md) |

The manual version and owned files are recorded in references/manual-version.json.
Its presence grants no permission. Do not overwrite custom managed pages.

## 1. Before a new Run

Before preparing project start, project continue or project recover, read the
installation page and perform its mandatory update sequence: exact binary
update, re-read version/capabilities, update already installed upstream workflow
packages from their recorded origins/refs, then project runners update --check and project runners update.
Preserve project settings and fixed refs. A catalog release outside a fixed ref
needs the owner's explicit selection. Local authored packages have no inferred
upstream. Failed/unknown checks stop the new launch; never silently use old bytes.
Read the newly installed skill and PROJECT.md before continuing. Reuse this
successful check within the same preparation; do not recursively update again.
Do not update while executing an existing issued Attempt or after every report.

List declared launches with PRIFLY_BIN project workflows --repository DIR --json.
An exact valid ID supplied by the developer needs no second choice. Never
substitute a similar ID. No launches means stop, not automatic installation.
A purpose recommendation is optional: use declared title/description and project
criteria, preserve every selectable ID, and honour a skipped/disabled advice.
Use {{question_tool}} only when available and applicable under its current
contract/mode; otherwise ask one explicit text question and wait without mutation.
For async tools wait for the actual user reply: receipt, preselection, dismissal
and timeout are not answers. Large finite choices use deterministic pages with
next/back/defer. Free text, paths and JSON stay free-form. Do not switch host
modes to obtain a question tool. A preference answer does not authorize effects.

Read project questionnaire --repository DIR --launch ID --json. Respect declared
defaults and standing answers; ask only missing applicable values. Unknown
applicability remains conditional. Preserve the original task text and URLs,
bind only the selected launch's declared ports with --input NAME=FILE or
--input-ref NAME=FILE, and never invent a universal brief or task port.
This host is {{host}}: use --host {{host}} when assisted/host-bound sources need it.
Profile /3 needs Git/workspace only when declared: use standing workspace or
ask worktree/checkout for required Git work. A missing input/host/workspace is
that choice, not a guessed value. Collect declared optional runtime preanswers.

Prepare with project questionnaire --prepare and exactly the selected inputs,
host, workspace, profile, policy and answers, plus
--expected-decision-catalog-digest DIGEST from the questionnaire. Prepare is
read-only: no import, claim or Run. Show the returned launch summary before
starting: exact package/inputs/programs/arguments/supporting files, answer
sources, effects and session_limits. active_timeout_ms is work time;
decision_wait_timeout_ms:null is unbounded question waiting. Legacy
legacy_absolute_timeout_ms includes human waiting. Naming preview is not reserved.
Obtain explicit confirmation of that summary and executable effects through an
applicable permission channel. Then call project start --repository DIR --launch
ID with exactly the prepared arguments, --expected-launch-digest DIGEST from
review_digest and --allow-execution only when authorized. If sources/answers/
bindings/skills change, prepare and review again; never drop a stale-digest check.
Legacy /2 retains its old contract: do not pass unsupported prepare/review flags
or silently migrate shared YAML. Read the launch page for that boundary.

For continue/recover read recovery first, show carried inputs/prefix/frontier/
actual tree and use its reviewed digest. Continuations are declarations, not
admission. Use the current source claim holder, preserve dirty bytes, and never
substitute raw run fork. Owner resolution attests effects, not successful work.

## 2. Drive the current Run

Read run next RUN_ID after start and every accepted report. For control/program
call run drive RUN_ID, then next again. A program runs inside drive; when a
client has a timeout, observe a real background process rather than starting
another driver. Awaiting_host means an Attempt is already issued: use its
next_command, normally session task --run RUN_ID --all. Waiting/terminal states
do not authorize invented work or a new Run. Use safe_next_actions on refusals.
Read arrived_from outputs for the accepted handoff reason and repeats for bounds.

Read the exact task's pinned context and permitted_effects. repository_workspace
names a path, not write permission. Only a workspace-write effect permits tree
changes. Otherwise use scratch and declared output slots; measured tree/HEAD
changes refuse effect_not_permitted. Use actual workspace_path and task paths,
never guessed claim paths. Index attempts by attempt_id, not list position.
When take_command is present, run it once before work and re-read task for
fresh CAS values when requesting a decision.

Follow decision_sheet/decision_context and pinned adapters. A declared request
uses exact Attempt/envelope/decision ID/current Run version. For session/6+,
--yield-execution sends yield_execution:true: after acceptance stop that delivery,
write no more files and submit no result until a fresh handoff. Read run decisions;
answer only an unanswered pending question with pending_request_digest and its
current version. A saved answer is not resumed work: drive, next, then fresh task.
Never send a raw native question as a declared decision without adapter mapping.
For an undeclared question follow applicable pinned instructions and actual
owner answers; stop the dependent task if none settles it. Do not choose a hidden
model answer. Decisions create no Approval, Grant or extra effect.

Write each host-owned output at its context.json slot and report the slot's
artifact_id/revision/canonical digest of actual bytes. Obtain the exact template
with session submit --template --run RUN_ID --attempt ATTEMPT_ID. Choose only
routed_verdicts, preserve envelope IDs, and submit --file FILE. Engine-owned
workspace-tree outputs take top-level workspace_trees locations, never invented
ArtifactRefs; read hosting for direct-child path requirements.

When question_report: required, report top-level answered_questions: every
question the Attempt met, its answer and basis, including handed decisions and
native skill questions. [] says no questions occurred; it is a statement, not a
default. Missing reporting refuses answered_questions_missing. Read decisions
for decision/input/instructions/person/judgement fields. With model_profile,
answer honestly honoured with the actual model, unavailable when this host cannot
choose, or declined with a reason. Never claim a separate agent/session or model
that did not run; a separate session is optional only when actually available.

Resource_busy identifies a holder; inspect capacity show, wait for settlement,
then drive this Run. Do not raise project or machine limits yourself. Unknown
external effects require owner inspection and permitted resolve/recovery, not
retry by assumption. No active host means no automatic wakeup.

## 3. Finish

Respect stop, pause, cancel and deadlines. Report actual status/outcome, outputs,
launch_summary and decision ledger, including policy answers and open obligations.
A process exit is not workflow success. Actor provenance does not prove a
separate human: host and owner may share one OS account. Keep the same Run until
its declared protocol permits completion or a reviewed continuation.
`
