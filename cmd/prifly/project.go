package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/projectwire"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

const projectProfileSource = `schema_version: prifly-project-profile/3
packages: {}
launches: {}
`

const projectLocalExample = `# Copy this file to local.yaml for machine-only overrides.
# local.yaml is ignored by Git and must not contain shared workflow rules.
# authority_root: /absolute/path/to/your/local/Pri-Fly/state
# prifly_executable: /absolute/path/to/prifly
`

// projectRunnerSkillTemplateBeforeStateID is the exact template v0.10.0
// emitted, kept only so `project runners update` still recognizes runners that
// release installed.
var projectRunnerSkillTemplateBeforeStateID = strings.NewReplacer(
	"project-launch-summary/1", "project-launch-summary/2",
	"chosen answers and their sources, and reasons the Run might still wait.", `chosen answers and their sources, and reasons the Run might still wait.
   Show session_limits for each exact step: limits.active_timeout_ms is its
   finite work allowance; decision_wait_timeout_ms null means "без ограничения
   времени" (unbounded waiting for one declared question). The /2 defaults are
   one hour of work and unbounded waiting, sealed in the definition. Do not
   guess whether an author omitted a field or explicitly chose the same value.
   legacy_absolute_timeout_ms instead means the old absolute report window,
   including human waiting; do not describe it as a pause-aware work budget.
   None of these values is a time limit for the whole Run.`,
	"question. Submit", `question with its sealed catalog title, description and real options.
   Explain what the current step needs and what each choice changes; do not
   invent a recommendation, permission or scope. Show the task's work/wait
   policy when available. Submit`,
	"not a command receipt's request_digest. Re-read the redelivered task.", `not a command receipt's request_digest. A successful answer means "answer
   saved", not "work resumed". Do not ask that known answer again. Drive the
   same Run, read run next, and fetch the current session task only when a
   handoff is available. Capacity, Pause/Stop or resource checks may keep the
   saved answer waiting; neither an old task nor a command receipt permits work.
   For a capacity conflict, explain "waiting for a free execution slot" and
   inspect capacity show; do not increase limits yourself. For a claim or
   resource refusal, explain that ownership of the working folder could not
   be confirmed, show the actual diagnostic, and inspect run explain and claim
   list. Use only the recovery action the authority permits and the developer
   authorizes; never renew/release a claim, change checkout or create a new Run
   to bypass it. No active host means no automatic wakeup.`,
).Replace(projectRunnerSkillTemplateBeforeTiming)

// projectRunnerSkillTemplateBeforeAttemptID is the exact template v0.11.0
// emitted, kept only so `project runners update` still recognizes runners that
// release installed.
var projectRunnerSkillTemplateBeforeAttemptID = strings.NewReplacer(
	"project-launch-summary/2", "project-launch-summary/3",
).Replace(projectRunnerSkillTemplateBeforeStateID)

// projectRunnerSkillTemplateBeforeEffects is the exact template 0.13.18 and
// earlier installed, frozen so a runner from those releases stays recognized.
var projectRunnerSkillTemplateBeforeEffects = strings.NewReplacer(
	`Handle only those tasks, regardless of
   their number; use separate host sessions only if the platform provides
   them. Read each task's pinned context from `+"`workspace`"+` and respect its`, `Handle only those tasks, however many
   there are; use separate host sessions only if the platform provides them.
   `+"`session task --all`"+` returns them as a list, but a Run keys
   `+"`run.attempts`"+` by `+"`attempt_id`"+`: read one by that ID, never by position.
   Read each task's pinned context from `+"`workspace`"+` and respect its`,
).Replace(projectRunnerSkillTemplateBeforeAttemptID)

// projectRunnerSkillTemplateBeforeOverlay is the exact template 0.13.19 and
// 0.13.20 installed, frozen so a runner from those releases stays recognized.
// 0.13.19 measures the effect boundary the runner was only asked to respect.
var projectRunnerSkillTemplateBeforeOverlay = strings.NewReplacer(
	`change that repository; otherwise use scratch and declared output slots.`,
	`change that repository; otherwise use scratch and declared output slots.
   This is measured, not trusted: a task without a workspace effect is handed
   the Run's workspaces as they stand, and its report is refused with
   `+"`effect_not_permitted`"+` if `+"`git status --porcelain --untracked-files=all`"+`
   or HEAD differs at submission -- put the workspace back and report again.
   Build or test byproducts among the named paths belong in .gitignore, which
   the mark respects; never widen a gate's effects to make room for them.`,
).Replace(projectRunnerSkillTemplateBeforeEffects)

// projectRunnerSkillTemplateBeforeWorkspace is the exact template 0.13.21
// through 0.13.23 installed, frozen so a runner from those releases stays
// recognized. 0.13.21 names the project's own addition beside this generated
// file, so a team keeps its rules there and `project runners update` keeps
// replacing the generated text. The host loads only SKILL.md; the sibling is
// read because these first lines say so, which is why they are conditional.
var projectRunnerSkillTemplateBeforeWorkspace = strings.NewReplacer(
	`PRIFLY_BIN with --project "$authority_root"; never edit authority state.
`,
	`PRIFLY_BIN with --project "$authority_root"; never edit authority state.

If PROJECT.md exists beside this file, read it right after this text: it is
this project's addition to the runner, and prifly project runners update
replaces this file only, never PROJECT.md. PROJECT.md wins where the two
conflict; it cannot widen what the engine enforces -- declared effects,
claimed workspaces and output slots are measured by the engine, not read from
text.
`,
).Replace(projectRunnerSkillTemplateBeforeOverlay)

// projectRunnerSkillTemplateBeforeAttemptField is the exact template 0.13.24
// through 0.13.30 installed, frozen so a runner from those releases stays
// recognized. 0.13.24 lets a launch declare its standing workspace mode; a host
// that reads it in the questionnaire has nothing to ask.
var projectRunnerSkillTemplateBeforeAttemptField = strings.NewReplacer(
	`in /3 is an ordinary input. Ask worktree or checkout only when Git work
   requires it, then pass `+"`--workspace worktree|checkout`"+`. Legacy /2 keeps`,
	`in /3 is an ordinary input. Ask worktree or checkout only when Git work
   requires it and the questionnaire names no `+"`workspace`"+`; a named one is the
   project's standing choice -- use it without asking. Pass
   `+"`--workspace worktree|checkout`"+` only to override it for this Run. Legacy /2 keeps`,
).Replace(projectRunnerSkillTemplateBeforeWorkspace)

// projectRunnerSkillTemplateBeforeEffectsRule is the exact template 0.13.32
// installed, frozen so a runner from that release stays recognized. The view
// keys run.attempts by `id`; the text said `attempt_id`, which is what the
// task calls the same value, and a pilot's host read one against the other.
var projectRunnerSkillTemplateBeforeEffectsRule = strings.NewReplacer(
	`   `+"`session task --all`"+` returns them as a list, but a Run keys
   `+"`run.attempts`"+` by `+"`attempt_id`"+`: read one by that ID, never by position.`,
	`   `+"`session task --all`"+` returns them as a list, but a Run keys
   `+"`run.attempts`"+` by `+"`id`"+` -- the value the task calls `+"`attempt_id`"+`:
   read one by that ID, never by position.`,
).Replace(projectRunnerSkillTemplateBeforeAttemptField)

// Current instructions are derived from the frozen previous template, never
// the reverse. A task names `repository_workspace` wherever its Run holds a
// workspace, including a read-only gate handed a materialised tree, so the
// path stopped being a permission the moment v8 existed: what a step may do
// there is `permitted_effects`, which is where the rule belonged all along.
// projectRunnerSkillTemplateBeforeShortening is the exact 0.13.36 text, kept so
// a runner an earlier release wrote is still recognised as generated.
var projectRunnerSkillTemplateBeforeShortening = strings.NewReplacer(
	`   `+"`permitted_effects`"+`. Only a task carrying `+"`repository_workspace`"+` may
   change that repository; otherwise use scratch and declared output slots.`,
	`   `+"`permitted_effects`"+`: it, and nothing else, says what this step may do.
   `+"`repository_workspace`"+` names where the Run's workspace is, not what you
   may do in it -- a read-only gate is handed that path to read a materialised
   tree. Change that repository only with a workspace-write effect; otherwise
   use scratch and declared output slots, and leave the tree as you found it.`,
).Replace(projectRunnerSkillTemplateBeforeEffectsRule)

// projectRunnerSkillTemplate is the current instruction. It was rewritten at
// 0.13.37 against measurement rather than taste: over three battle Runs a host
// used two of its eight numbered steps, and the rest described paths that never
// occur under a project with standing answers -- the legacy /2 profile, the
// catalog dialogue, the refusals the tool now answers for itself. A cold start
// on another machine spent twenty-five minutes reading them. What the tool does
// not say still lives here; what it says better than prose was removed.
var projectRunnerSkillTemplateBeforeContinuation = strings.Replace(projectRunnerSkillTemplateCurrent, "Read outstanding handoffs with", projectRunnerControlLoopInstructions+"\nRead outstanding handoffs with", 1)
var projectRunnerSkillTemplateBeforeExplicitHead = strings.Replace(projectRunnerSkillTemplateBeforeContinuation, "## 1. Start\n", "## 1. Start\n"+projectRunnerContinuationInstructions, 1)
var projectRunnerSkillTemplateBeforeDeclaredContinuation = strings.Replace(projectRunnerSkillTemplateBeforeContinuation, "## 1. Start\n", "## 1. Start\n"+projectRunnerExplicitHeadInstructions, 1)

// The continuation paragraph used to speak for one package: an implementation
// saved in Git, its head and changed files, an implement route. A continuation
// is whatever the continuing workflow declares, so the host is told only what
// the tool does for any workflow.
var projectRunnerSkillTemplateBeforeHandoff = strings.Replace(projectRunnerSkillTemplateBeforeContinuation, "## 1. Start\n", "## 1. Start\n"+projectRunnerDeclaredContinuationInstructions, 1)

// A host that picked a Run up after someone else read why it was here from the
// conversation it never saw. run next says it now: the result that led to the
// action and, once the Run has ended, what continues it.
var projectRunnerSkillTemplateBeforeResume = strings.Replace(projectRunnerSkillTemplateBeforeContinuation, "## 1. Start\n", "## 1. Start\n"+projectRunnerDeclaredContinuationInstructions+projectRunnerHandoffInstructions, 1)

// A workflow may resume its own stopped Runs, and the host does that with the
// launch the Run was started with.
var projectRunnerSkillTemplateBeforeAwaitingHost = strings.Replace(projectRunnerSkillTemplateBeforeContinuation, "## 1. Start\n", "## 1. Start\n"+projectRunnerDeclaredContinuationInstructions+projectRunnerHandoffInstructions+projectRunnerResumeInstructions, 1)

// A host read idle right after its start while its first task waited for it.
// From next 42 that is awaiting_host, and the host is told what to do with it.
var projectRunnerSkillTemplateBeforeQuestions = strings.Replace(projectRunnerSkillTemplateBeforeContinuation, "## 1. Start\n", "## 1. Start\n"+projectRunnerDeclaredContinuationInstructions+projectRunnerHandoffInstructions+projectRunnerResumeInstructions+projectRunnerAwaitingHostInstructions, 1)

// From state 41 a report lists the questions its step answered. The old rule
// for an undeclared native question ended in "do not claim that Pri-Fly
// recorded the answer"; the host's statement is now recorded, so the rule says
// where it goes instead.
var projectRunnerSkillTemplateBeforeDecisionKeys = strings.NewReplacer(
	"\n## 3. Finish\n", "\n"+projectRunnerQuestionInstructionsBeforeDecisionKeys+"## 3. Finish\n",
	projectRunnerNativeQuestionRuleBeforeQuestions, projectRunnerNativeQuestionRule,
).Replace(projectRunnerSkillTemplateBeforeQuestions)

// 0.13.69 named a decision only by its catalog id, which a host never sees:
// the pilot answered the planning mode from core:package_profile and was
// refused. The id or the handed key are both accepted now, and the text says so.
var projectRunnerSkillTemplateBeforeResources = strings.NewReplacer(
	"\n## 3. Finish\n", "\n"+projectRunnerQuestionInstructions+"## 3. Finish\n",
	projectRunnerNativeQuestionRuleBeforeQuestions, projectRunnerNativeQuestionRule,
).Replace(projectRunnerSkillTemplateBeforeQuestions)

// From state 42 a stage may wait for an exclusive resource another Run holds.
// The host is told it is a wait, not a failure, and not its limit to raise.
var projectRunnerSkillTemplate = strings.Replace(projectRunnerSkillTemplateBeforeResources, "\n## 3. Finish\n", "\n"+projectRunnerResourceInstructions+"## 3. Finish\n", 1)

const projectRunnerResourceInstructions = "A drive refused with `resource_busy` is a wait, not a failure: the project\n" +
	"said this stage does not run beside the same stage of another Run, and the\n" +
	"refusal names the Run holding it. Nothing ran. Tell the developer which\n" +
	"resource and which Run, then drive the same Run again once that holder has\n" +
	"settled (`capacity show` lists who holds each resource). Do not raise the\n" +
	"limit yourself: it is the project's in extend.yaml and this machine's in\n" +
	"local.yaml.\n\n"

var projectRunnerQuestionInstructions = strings.Replace(projectRunnerQuestionInstructionsBeforeDecisionKeys,
	"`basis`: `decision` with `decision_id` (a decision this Run declares), `input`\n",
	"`basis`: `decision` with `decision_id` (a decision this Run declares: its id,\n"+
		"or the `decision_context` key you were handed it under, such as\n"+
		"`core:package_profile`), `input`\n", 1)

const projectRunnerQuestionInstructionsBeforeDecisionKeys = "When the task names `take_command`, run it once as you take the task, before\n" +
	"the work: reading a task records nothing, and without it the operator cannot\n" +
	"tell the time the task waited for you from your working time.\n\n" +
	"When the task says `question_report: required`, the report carries\n" +
	"`answered_questions`: every question the step met during this attempt and\n" +
	"what the work went on with -- a question the pinned skill asks in its own chat\n" +
	"included, and a declared decision you took from `decision_context` included.\n" +
	"Each entry has `question` as it was asked, the `answer` you went on with, and\n" +
	"`basis`: `decision` with `decision_id` (a decision this Run declares), `input`\n" +
	"with `port` (a step input, such as a handoff, that settled it), `instructions`\n" +
	"(the step's instructions or context said so), `person` (someone answered in\n" +
	"this session) or `judgement` (you decided). Add `asked_by` (the skill or step\n" +
	"that asked) and `options` when there were any. An empty list says the step\n" +
	"met no question: it is a statement, not a default, and the operator reads this\n" +
	"list after the Run to see where the work was steered. A report without it is\n" +
	"refused as `answered_questions_missing`.\n\n"

const projectRunnerNativeQuestionRuleBeforeQuestions = "Pri-Fly does not intercept native questions automatically.\n" +
	"For an undeclared native skill question, stop that task, explain the limitation and ask the\n" +
	"developer; do not choose a hidden model answer, invent a decision ID, or claim\n" +
	"that Pri-Fly recorded the answer."

const projectRunnerNativeQuestionRule = "Pri-Fly does not intercept native questions automatically.\n" +
	"For an undeclared native skill question that neither the step's inputs nor its\n" +
	"instructions settle, stop that task, explain the limitation and ask the\n" +
	"developer; do not choose a hidden model answer or invent a decision ID. Every\n" +
	"question the step met goes into `answered_questions` with the basis it really\n" +
	"had: that list, not the chat, is what the operator reads after the Run."

const projectRunnerAwaitingHostInstructions = "When `run next` answers `awaiting_host`, an Attempt is already issued and waits\n" +
	"for you: run the command in its `next_command` (`session task --run RUN_ID\n" +
	"--all`) and take that Attempt. `idle` means nobody waits on anybody. The\n" +
	"answer's `step_effects` names what each step declared it may change.\n\n"

// projectRunnerSkillTemplateBeforeModelProfile is the text as it stood before a
// task could name the model profile its step declared, derived from the current
// one rather than copied: a second literal is a second place to edit wrongly.
var projectRunnerSkillTemplateBeforeModelProfile = strings.NewReplacer(projectModelProfileInstructions, "").Replace(projectRunnerSkillTemplateCurrent)

// projectRunnerSkillTemplateBeforeTranslation is the text as it stood when a
// task named the declared profile but nothing said what the name meant.
var projectRunnerSkillTemplateBeforeTranslation = strings.NewReplacer(projectModelProfileTranslationInstructions, "").Replace(projectRunnerSkillTemplateCurrent)

// projectModelProfileInstructions is the paragraph itself, named so the frozen
// text above can be expressed as its absence.
const projectModelProfileInstructions = "\nA task carrying `model_profile` names what the step's author wanted from the\n" +
	"model, and the report must answer it or be refused. Three answers exist and one\n" +
	"of them is always true: `honoured` with the model you actually used,\n" +
	"`unavailable` when this host does not let you choose, `declined` with why you\n" +
	"chose otherwise. Say which one honestly -- Pri-Fly cannot check the answer and\n" +
	"does not pretend to, so a wrong one is simply a false record. Being unable to\n" +
	"choose is not a failure and needs no apology; claiming a model you did not use\n" +
	"is the only real mistake here.\n" + projectModelProfileTranslationInstructions

// projectModelProfileTranslationInstructions is the second paragraph, named
// separately so each frozen text can be expressed as the absence of exactly
// what its release added.
const projectModelProfileTranslationInstructions = "\n" +
	"When the task also carries `model_profile_translation`, that is the project\n" +
	"saying what the name means here -- a map of values, plus the source that said\n" +
	"so. Start the step's session with it and answer `honoured` with the model you\n" +
	"actually used. Without it nobody has decided yet: do the work here and answer\n" +
	"`unavailable`, which is the truth and costs nothing.\n"

const projectRunnerControlLoopInstructions = "\nAfter every accepted session report, read `run next RUN_ID` again. For `control` or\n" +
	"`program`, call `run drive RUN_ID`, then read `run next RUN_ID` again. For\n" +
	"`assisted_session`, take only the issued Attempt, submit its result, and repeat\n" +
	"this loop. For waiting or terminal state, do not invent work, retry, or a\n" +
	"different skill. A separate session is optional: use one only when this host\n" +
	"actually provides a separate-session mechanism. When it does not, perform the\n" +
	"Attempt in this host and report `model_profile` as `unavailable`; never claim a\n" +
	"subagent or fork that did not run.\n"

const projectRunnerContinuationInstructions = "\nFor a completed partial or rejected Run whose implementation is already\n" +
	"saved in Git, choose the declared continuation launch. Call `project continue\n" +
	"--prepare --launch ID --source-run RUN_ID` with the selected host, workspace\n" +
	"and decision answers; show its source refs, Git head and changed files. Then\n" +
	"call `project continue --launch ID --source-run RUN_ID --expected-launch-digest\n" +
	"DIGEST` with the same options. Do not call raw `run fork`, extract refs from\n" +
	"Run JSON, or start the ordinary implement route. After every accepted report,\n" +
	"read `run next` again and follow only its issued action.\n\n"

const projectRunnerExplicitHeadInstructions = "\nFor a completed partial or rejected Run whose implementation is saved in Git,\n" +
	"choose the declared continuation launch from the primary Project checkout.\n" +
	"If its SHA is not the checkout HEAD, use its full 40-character SHA as\n" +
	"`--implementation-head SHA` and select `--workspace worktree` on both\n" +
	"`project continue --prepare --launch ID --source-run RUN_ID` and the start\n" +
	"call with `--expected-launch-digest DIGEST`. Review the source refs, Git head\n" +
	"and changed files. An active child is named by `project_continue_active_child`: inspect\n" +
	"that Run before starting another. Only intentional independent work uses\n" +
	"`--allow-duplicate-continuation` on both calls. If this installed CLI lacks\n" +
	"`--implementation-head`, report the blocker; do not merge unverified work or\n" +
	"change project preflight merely to bypass the missing CLI input. Do not call\n" +
	"raw `run fork`, extract refs from Run JSON, or start the ordinary implement\n" +
	"route. After every accepted report, read `run next` and follow its action.\n\n"

const projectRunnerDeclaredContinuationInstructions = "\nTo continue a finished Run, choose a launch whose workflow declares a\n" +
	"continuation. Call `project continue --prepare --launch ID --source-run RUN_ID`\n" +
	"with the selected host and decision answers, and show what it returns: where\n" +
	"each carried input comes from in the source Run, and the source Run's tree the\n" +
	"new Run takes over as it was left, with every file its steps left there. Then\n" +
	"call `project continue --launch ID\n" +
	"--source-run RUN_ID --expected-launch-digest DIGEST` with the same options.\n" +
	"`project_continue_undeclared` means that launch's workflow does not continue\n" +
	"Runs: choose another launch or report it. An active child is named by\n" +
	"`project_continue_active_child`: inspect that Run before starting another;\n" +
	"only intentional independent work uses `--allow-duplicate-continuation` on both\n" +
	"calls. Do not call raw `run fork` or extract refs from Run JSON. After every\n" +
	"accepted report, read `run next` and follow its action.\n\n"

const projectRunnerHandoffInstructions = "When `run next` names `arrived_from`, that is the accepted result that led to\n" +
	"the current action: after a step returned `blocked`, its outputs there hold\n" +
	"the reason it handed over. Take the reason from there and from the inputs the\n" +
	"task gives you, never from an earlier conversation. `repeats` says which\n" +
	"iteration of a bounded loop this is and where the workflow goes at its limit.\n" +
	"For a finished Run whose `run next` lists `continuations`, offer `project\n" +
	"continue` with a launch of one of those workflows.\n\n"

const projectRunnerResumeInstructions = "When `continuations` lists the Run's own workflow, it resumes that Run: call\n" +
	"`project continue` with the launch the Run was started with. Show what prepare\n" +
	"returns under `recovery`: the stage it starts again from, the accepted stages\n" +
	"it carries and the tree it takes over. The source Run's inputs are taken as\n" +
	"they were; pass no `--input`. `--from-stage STAGE` starts again from an earlier\n" +
	"accepted stage. `resume_undeclared` means the workflow does not resume this\n" +
	"Run; `resume_prefix_empty` means nothing would be carried: start anew.\n\n"

const projectRunnerSkillTemplateCurrent = `---
name: prifly-run
description: Start and host one declared Pri-Fly project workflow.
---

# Pri-Fly project host

Host one declared launch of this project. Follow the workflow's inputs, ready
tasks, permitted effects, decisions and outputs; do not add stages or process
rules of your own. If PROJECT.md exists beside this file, read it right after this text:
it is this project's addition to the runner, and ` + "`project runners update`" + `
replaces this file only, never PROJECT.md. PROJECT.md wins where the two
conflict; it cannot widen what the engine enforces -- declared effects, claimed
workspaces and output slots are measured by the engine, not read from text.

Read .prifly/local.yaml for authority_root and prifly_executable, and use that
exact executable as PRIFLY_BIN. Every authority command takes
--project "$authority_root". Never edit authority state by hand.

The tool names its own way out. Read ` + "`safe_next_actions`" + ` on a refusal and
` + "`run next RUN_ID`" + ` for the move a Run has; both are answers, not suggestions. Two
sections at the end cover situations most projects never meet -- read them when
the tool sends you there, not before.

## 1. Start

` + "`PRIFLY_BIN project workflows --repository \"$PWD\" --json`" + ` lists launches. If the
developer named no exact launch ID, show the list and wait; do not infer one
from task wording or nearby files.

` + "`PRIFLY_BIN project questionnaire --repository \"$PWD\" --launch ID --json`" + ` says what
this launch declares. Its project_profile_version distinguishes /3 from legacy
/2; never migrate shared YAML automatically. Answer only what it declares, in
one continuous questionnaire: package profile where declared, applicable
preflight answers, optional runtime preanswers, attended or autonomous policy.
Re-read it with the selected ` + "`--package-profile`" + `, ` + "`--decision-policy`" + `,
` + "`--preflight-answer ID=JSON`" + ` and ` + "`--runtime-answer ID=JSON`" + ` values. Use its
decision_states and declared conditions; unknown applicability is conditional,
not false. A standing answer in the project's extend.yaml is already an answer
-- preserve it and ask only for what is missing. Autonomous may use only
catalog-permitted automatic choices.

Collect typed inputs with ` + "`--input NAME=FILE`" + ` or ` + "`--input-ref NAME=FILE`" + `.
Respect declared defaults and ask for missing required values; never invent a task or
brief. A preflight answer whose destination is a launch input already binds
that port -- do not pass it again. This host is {{host}}: pass
` + "`--host {{host}}`" + ` only when the contract needs assisted execution or host-bound
sources. No Git work in /3 means no workspace
   question or claim; ask worktree or checkout only when Git work requires it
and the questionnaire names no workspace, then pass
` + "`--workspace worktree|checkout`" + `. A missing host, input or workspace diagnostic
calls for that choice, not a guessed value.

Prepare with
` + "`PRIFLY_BIN project questionnaire --repository \"$PWD\" --launch ID --prepare --json`" + `,
the same selected host, workspace, inputs, profile, policy and answers, and
` + "`--expected-decision-catalog-digest DIGEST`" + ` from the questionnaire.
Prepare is read-only: it compiles, it does not import, claim, create a Run or execute.
Then show the returned project-launch-summary/3 before starting -- exact package,
inputs, programs, arguments and supporting files, chosen answers and their
sources, and session_limits for each exact step: ` + "`limits.active_timeout_ms`" + ` is
that step's finite work allowance, and ` + "`decision_wait_timeout_ms: null`" + ` means
unbounded waiting for one declared question. On legacy /2 the same field is
legacy_absolute_timeout_ms, the old absolute report window including human
waiting. Obtain explicit confirmation of that summary and of any executable
effects.

Then call
` + "`PRIFLY_BIN project start --repository \"$PWD\" --launch ID`" + ` with the same selected host and
exactly the prepared arguments, without ` + "`--prepare`" + `, adding ` + "`--expected-launch-digest DIGEST`" + ` from the
summary's review_digest and ` + "`--allow-execution`" + ` only when authorized. If sources,
files, answers or bindings changed, prepare again and show the new summary;
never drop a stale-digest check to force progress.
For legacy /2, do not pass --prepare or --expected-launch-digest: the checked summary needs an explicit
profile migration. Keep the returned launch_summary for the final report.

## 2. Drive

` + "`run next RUN_ID`" + ` says what the Run has: the action, the stage, and for a ready
stage ` + "`stage_work`" + ` -- ` + "`assisted_session`" + ` (it hands you a task), ` + "`program`" + ` (the
driver runs a program to completion inside your call) or ` + "`control`" + `. A program
runs inside ` + "`run drive RUN_ID`" + `, so start the driver in the background if your
client has a timeout. For a ready program stage the answer also carries
` + "`program_environment`" + `: the variables that program will be given, by name, and
the place a declared source reads from. It is read from what this Run sealed at
its start, so a machine-local setting changed afterwards is visibly not in it.

Read outstanding handoffs with ` + "`session task --run RUN_ID --all`" + `, which hands out
every listed attempt and writes each task document into its own workspace.
Index ` + "`run.attempts`" + ` by ` + "`id`" + ` -- the value the task calls ` + "`attempt_id`" + ` -- never by
position: a host that read it as a list got "Cannot index object with number"
and abandoned the field.

For each task: read its pinned context from ` + "`workspace`" + ` and respect
` + "`permitted_effects`" + `: it, and nothing else, says what this step may do.
` + "`repository_workspace`" + ` names where the Run's workspace is, not what you may do
in it -- a read-only gate is handed that path to read a materialised tree.
Change that repository only with a workspace-write effect; otherwise use
scratch and declared output slots, and leave the tree as you found it. This is
measured, not trusted: a step without a workspace effect is refused with
` + "`effect_not_permitted`" + ` if the tree or HEAD differs at submission, and the refusal
names the paths. Build and test byproducts among them belong in .gitignore,
which the mark respects; never widen a gate's effects to make room for them.

Carry applicable ` + "`decision_sheet`" + ` and ` + "`decision_context`" + ` values into the pinned
instructions without replacing them or asking them again. Write each host-owned
output to the port path in ` + "`context.json`" + ` and report it in ` + "`outputs`" + ` with that
slot's ` + "`artifact_id`" + `, ` + "`revision`" + ` and the ` + "`digest`" + ` of the actual bytes. Pri-Fly
fills workspace-tree slots itself; never invent a ref or report an unwritten
port. Submit the typed result, then drive the same Run.

A task carrying ` + "`model_profile`" + ` names what the step's author wanted from the
model, and the report must answer it or be refused. Three answers exist and one
of them is always true: ` + "`honoured`" + ` with the model you actually used,
` + "`unavailable`" + ` when this host does not let you choose, ` + "`declined`" + ` with why you
chose otherwise. Say which one honestly -- Pri-Fly cannot check the answer and
does not pretend to, so a wrong one is simply a false record. Being unable to
choose is not a failure and needs no apology; claiming a model you did not use
is the only real mistake here.

When the task also carries ` + "`model_profile_translation`" + `, that is the project
saying what the name means here -- a map of values, plus the source that said
so. Start the step's session with it and answer ` + "`honoured`" + ` with the model you
actually used. Without it nobody has decided yet: do the work here and answer
` + "`unavailable`" + `, which is the truth and costs nothing.

## 3. Finish

Continue only while the Run permits progress; respect pause, stop, cancel and
deadlines. A suggested next action is not authority to retry or widen scope.
At completion report the actual outcome, outputs,
launch_summary when present and decision ledger, including policy-selected answers and any remaining
obligations. Do not present actor provenance as proof that a separate human
answered: the local owner and host can share the same OS account. Decisions
create no Approval, Grant or new effect.

When a Run breaks technically and reaches no outcome, ` + "`run next`" + ` names
` + "`run.reopen`" + `: it runs that stage again without repeating the finished ones.

## Declared questions

Most projects answer everything before the Run and never reach this. If
` + "`run next`" + ` says ` + "`waiting_decision`" + `, read ` + "`run decisions RUN_ID`" + ` and ask exactly
that declared question with its sealed title, description and real options,
explaining what each choice changes; do not invent a recommendation, permission
or scope. For a finite choice use your host's native question tool
({{question_tool}}) rather than Markdown buttons, keep the real mutually
exclusive options, and never turn a recommendation into a default; if the tool
is unavailable, ask one explicit text question and wait without mutation. Ask
one dependent decision at a time. For a larger set use deterministic
pages with navigation and refusal, without hiding choices. RunBrief text, file
paths and arbitrary JSON values stay free-form: they are not a finite choice.

Answer with
` + "`run decision RUN_ID answer --decision ID --request-digest DIGEST --expected-run-version N --value JSON`" + `,
taking the ID, pending_request_digest and version from the current read, not
from a command receipt. A successful answer means "answer
   saved", not "work resumed": do not ask that known answer again, drive the
same Run and read ` + "`run next`" + `. Capacity, a stop or a resource check may keep the
saved answer waiting; neither an old task nor a receipt permits work.
No active host means no automatic wakeup.

A pinned package adapter may turn one exact declared runtime question into a
Pri-Fly decision with
` + "`run decision RUN_ID request --attempt ATTEMPT_ID --envelope-digest DIGEST --decision ID --expected-run-version N`" + `,
adding ` + "`--yield-execution`" + ` for assisted-session/6 and later. That flag sends
DecisionRequest/2 with yield_execution:true: after acceptance, stop using that
delivery -- write no more files and submit no result for it. It is cooperative
transfer, not suspension of an external process.

Pri-Fly does not intercept native questions automatically.
For an undeclared native skill question, stop that task, explain the limitation and ask the
developer; do not choose a hidden model answer, invent a decision ID, or claim
that Pri-Fly recorded the answer.

## Installing a workflow

Only when the developer explicitly asks, search with
` + "`project workflows search [QUERY] --json`" + ` and install their exact choice with
` + "`project workflows add NAME --repository \"$PWD\" --json`" + `. Search results are not
installation requests, and installation neither seals nor executes anything.
` + "`project workflows update NAME --ref REF`" + ` rewrites files in the tree: run it on a
clean tree and record the change in version control, because a launch whose
preflight requires a clean tree is refused otherwise. Without ` + "`--ref`" + ` the update
stays on the reference the install pinned.
`

const projectRunnerSkillTemplateBeforeTiming = `---
name: prifly-run
description: Start and host one declared Pri-Fly project workflow.
---

# Pri-Fly project host

Follow the selected workflow's inputs, ready tasks, permitted effects,
decisions and outputs. Operate the CLI session protocol yourself; do not add
stages or process rules. All authority commands below use the exact local
PRIFLY_BIN with --project "$authority_root"; never edit authority state.

1. Read .prifly/local.yaml for authority_root and prifly_executable. Use that
   exact executable as PRIFLY_BIN, not an assumed PATH entry. List launches
   with PRIFLY_BIN project workflows --repository "$PWD" --json. If the
   developer has not named one exact launch ID, show the list and wait for
   their choice. Do not infer a default from task wording or nearby files.
2. Read ` + "`PRIFLY_BIN project questionnaire --repository \"$PWD\" --launch ID --json`" + `.
   Use its project_profile_version to distinguish /3 from legacy /2, not the
   questionnaire response version. Never migrate shared YAML automatically.
   Keep one continuous questionnaire: select a package profile only when
   declared, collect applicable preflight answers, offer optional runtime
   preanswers, and choose the attended or autonomous policy. Re-read it with
   the selected ` + "`--package-profile`" + `, ` + "`--decision-policy`" + `,
   ` + "`--preflight-answer ID=JSON`" + ` and ` + "`--runtime-answer ID=JSON`" + ` values.
   Use its decision_states and declared conditions; unknown applicability is
   conditional, not false. Do not require optional runtime answers or ask
   questions for inapplicable entries. Preserve a supplied exact choice and
   ask only for missing values. Autonomous can use only catalog-permitted
   automatic choices; do not promise unattended execution from an empty list.
3. Collect the selected workflow's typed inputs using ` + "`--input NAME=FILE`" + `
   or ` + "`--input-ref NAME=FILE`" + `. Respect declared defaults and ask for missing
   required values; never invent a task or brief for a file-only workflow.
   In /3, an applicable preflight answer with destination launch_input already
   binds its port: do not also pass that port through --input or --input-ref;
   using such an answer in legacy /2 requires explicit profile /3 migration.
   This host is {{host}}: pass ` + "`--host {{host}}`" + ` only when its contract needs
   assisted execution or host-bound sources (and for legacy profile /2).
   Never infer a host from folders or read another host's skills. Pass
   ` + "`--brief FILE`" + ` only for the legacy required brief; a declared typed brief
   in /3 is an ordinary input. Ask worktree or checkout only when Git work
   requires it, then pass ` + "`--workspace worktree|checkout`" + `. Legacy /2 keeps
   its required Git workspace choice. No Git work in /3 means no workspace
   question or claim. A missing-host/input/workspace diagnostic
   calls for that choice, not a guessed value or an automatic profile rewrite.
4. For /3 only, prepare with ` + "`PRIFLY_BIN project questionnaire --repository \"$PWD\" --launch ID --prepare --json`" + `
   and the same selected host, workspace, inputs, profile, policy and answer
   arguments intended for start, plus ` + "`--expected-decision-catalog-digest DIGEST`" + `
   from the questionnaire. If local programs are declared, show their logical
   names and local paths; any ` + "`project local set --allow-executable NAME=PATH`" + `
   change needs the owner's explicit permission. ` + "`--allow-execution`" + ` lets
   prepare validate those selected bindings but does not execute or grant
   anything. Prepare is read-only: temporary compilation is allowed, not
   package import, repository claim, Run creation or worker execution.
5. For /3, show the returned project-launch-summary/1 before starting: exact package,
   inputs, resource/effect requirements, programs/arguments/supporting files,
   chosen answers and their sources, and reasons the Run might still wait.
   Obtain explicit confirmation of that summary and any executable effects.
   Then call ` + "`PRIFLY_BIN project start --repository \"$PWD\" --launch ID --expected-launch-digest DIGEST`" + `
   using its review_digest and exactly the prepared arguments (without
   ` + "`--prepare`" + `), including ` + "`--allow-execution`" + ` only when authorized.
   If sources, files, answers or bindings changed, prepare again and show the
   new summary before any start retry. Never drop a stale-digest check to
   force progress. Start may execute managed tasks immediately; it does not
   start a model or provider. Keep its launch_summary for the final report.
   For legacy /2, do not pass --prepare or --expected-launch-digest: explain
   that the checked summary requires an explicit profile migration. Show the
   collected inputs, profile, answers, policy and workspace choice and obtain
   confirmation, then use project start with those selected arguments, its
   required host/brief/workspace and --expected-decision-catalog-digest from
   the questionnaire. Do not claim a checked summary or invent launch_summary.
6. Follow ` + "`run next RUN_ID`" + ` and read outstanding handoffs with
   ` + "`session task --run RUN_ID --all`" + `. Handle only those tasks, regardless of
   their number; use separate host sessions only if the platform provides
   them. Read each task's pinned context from ` + "`workspace`" + ` and respect its
   ` + "`permitted_effects`" + `. Only a task carrying ` + "`repository_workspace`" + ` may
   change that repository; otherwise use scratch and declared output slots.
   Carry applicable ` + "`decision_sheet`" + ` and ` + "`decision_context`" + ` values into
   the pinned instructions without replacing them or asking them again.
   Write each host-owned output to the port path in ` + "`context.json`" + ` and
   report it in ` + "`outputs`" + ` with that slot's ` + "`artifact_id`" + `, ` + "`revision`" + ` and
   the ` + "`digest`" + ` of the actual bytes. Pri-Fly seals them; do not invent refs
   or report unwritten ports. Pri-Fly fills workspace-tree output slots itself.
   Submit the typed result, then drive the same Run.
7. For ` + "`waiting_decision`" + `, read ` + "`run decisions RUN_ID`" + ` and ask its declared
   question. Submit ` + "`run decision RUN_ID answer --decision ID --request-digest DIGEST --expected-run-version N --value JSON`" + `
   with the current read's exact ID, pending_request_digest and Run version,
   not a command receipt's request_digest. Re-read the redelivered task.
   For an undeclared native skill question, stop that task, explain the
   limitation and ask the developer; do not choose a hidden model answer,
   invent a decision ID or claim that Pri-Fly recorded the native answer.
8. Continue only while the Run permits progress. Respect pause, stop, cancel,
   deadlines and uncertain outcomes; a suggested next action is not authority
   to retry or widen scope. At completion report the actual outcome, outputs,
   launch_summary when present and decision ledger, including policy-selected answers and
   any remaining obligations. Do not present actor provenance as proof that
   a separate human answered: local owner and host can share the same OS
   account. Decisions do not create Approval, Grant or new effects. Unknown
   skill questions and conditional waits prevent an unattended guarantee.
`

// Frozen pre-neutral forms below are recognition-only. Their shared suffixes
// must stay byte-identical when the current runner changes.
const projectRunnerSkillTemplateBeforeNeutral = `---
name: prifly-run
description: Start and host one declared Pri-Fly project workflow.
---

# Pri-Fly project host

You are the host of the Pri-Fly run. Do not ask the developer to operate
Pri-Fly's internal session protocol: do that work yourself and ask the
developer only at the workflow's declared decision points.

1. Read .prifly/local.yaml to find authority_root and prifly_executable. Use
   that exact executable as PRIFLY_BIN; do not assume prifly is on PATH. List
   available launches with PRIFLY_BIN project workflows --repository "$PWD"
   --json. If the developer did not name one exact launch ID, show this list
   and wait for a choice. Never infer a default from the task wording.
2. This host is {{host}}. Do not read skills from another host directory or
   infer host from directories on disk. Before starting a selected launch, read
   ` + "`PRIFLY_BIN project questionnaire --repository \"$PWD\" --launch ID --json`" + `.
   Run one continuous questionnaire: first worktree or checkout, then package
   profile when listed, then only preflight decisions whose ` + "`when`" + ` clause matches
   that profile and the preceding typed answers, then attended or autonomous policy, and finally a summary and
   explicit confirmation. A supplied exact choice may prefill its question;
   never infer a missing one. Autonomous may use only entries marked automatic;
   it does not authorize an undeclared or scope-changing choice. Until the
   confirmation, do not compile, claim a repository, register a package or
   create a Run.
3. For a selected workflow, read all listed inputs, require every required
   value and ask only for values that are missing; optional values are passed
   only when the developer supplies them. After the one confirmation invoke
   exactly
   ` + "`PRIFLY_BIN --project \"$authority_root\" project start --repository \"$PWD\" --launch ID --host {{host}} --brief FILE --workspace worktree|checkout`" + `
   plus the selected ` + "`--package-profile`" + `, ` + "`--decision-policy`" + ` and repeatable
   ` + "`--preflight-answer ID=JSON`" + ` values, and the questionnaire's
   ` + "`--expected-decision-catalog-digest`" + `, with normal ` + "`--input`" + ` or ` + "`--input-ref`" + ` bindings. This command seals the
   declared package and drives only to the first honest handoff; it does not
   start a model, provider or background agent.
4. For every outstanding session task, read its pinned skill and sealed
   context from ` + "`workspace`" + `. Treat ` + "`decision_sheet`" + ` and
   ` + "`decision_context`" + ` as exact choices already made by the developer:
   carry applicable values into the skill invocation and never ask the same
   declared question again. A package profile is part of the sheet; follow the
   pinned package instructions for its argument form. For a workspace-write task, make repository
   changes only in ` + "`repository_workspace`" + `; never put context or outputs there.
   Fill every output slot the task does not close itself: write the bytes to
   the path ` + "`context.json`" + ` gives that port, then report it under
   ` + "`outputs`" + ` with the ` + "`artifact_id`" + ` and ` + "`revision`" + ` that same file gives
   and a ` + "`digest`" + ` of the bytes you wrote. Pri-Fly seals those bytes itself;
   never invent an artifact identity and never report a port you did not fill.
   A port bound to a workspace tree is filled by Pri-Fly, not by you.
   Submit the typed result, then drive the Run. When two reviewer tasks
   are present, handle both; use separate agent sessions only when the host
   platform actually provides them.
5. Continue until the Run completes. When ` + "`run next RUN_ID`" + ` says
   ` + "`waiting_decision`" + `, read ` + "`run decisions RUN_ID`" + `, ask the one declared
   question, then call ` + "`run decision RUN_ID answer --decision ID --request-digest DIGEST --expected-run-version N --value JSON`" + `
   with the exact values from that read: ` + "`--request-digest`" + ` is its
   ` + "`pending_request_digest`" + `, not the ` + "`request_digest`" + ` every command
   receipt carries for its own payload. Then resume the same session task. Never treat a skill's native question as a Pri-Fly decision
   unless it arrived through that protocol. Other questions declared by the
   workflow, such as accepted improvements or another bounded batch, are for
   the developer; successful exits are silent. A gate's suggested next action is never an
   automatic command. TaskInput is a local, provider-neutral intake boundary,
   not a GitLab/GitHub/Jira adapter: do not claim automatic tracker reading or
   edit the external issue unless the developer
   separately asks for that action.
`

// projectRunnerSkillTemplateBeforeRequestDigest is the exact template v0.8.0
// wrote. A past release has to be kept as text: the accepted set used to be
// derived from the template above by removing its most recent blocks, so
// editing the template silently stopped recognising what every earlier release
// had installed, and `project runners update` refused the very files it exists
// to replace. Freeze the current text here before changing it.
const projectRunnerSkillTemplateBeforeRequestDigest = `---
name: prifly-run
description: Start and host one declared Pri-Fly project workflow.
---

# Pri-Fly project host

You are the host of the Pri-Fly run. Do not ask the developer to operate
Pri-Fly's internal session protocol: do that work yourself and ask the
developer only at the workflow's declared decision points.

1. Read .prifly/local.yaml to find authority_root and prifly_executable. Use
   that exact executable as PRIFLY_BIN; do not assume prifly is on PATH. List
   available launches with PRIFLY_BIN project workflows --repository "$PWD"
   --json. If the developer did not name one exact launch ID, show this list
   and wait for a choice. Never infer a default from the task wording.
2. This host is {{host}}. Do not read skills from another host directory or
   infer host from directories on disk. Before starting a selected launch, read
   ` + "`PRIFLY_BIN project questionnaire --repository \"$PWD\" --launch ID --json`" + `.
   Run one continuous questionnaire: first worktree or checkout, then package
   profile when listed, then only preflight decisions whose ` + "`when`" + ` clause matches
   that profile and the preceding typed answers, then attended or autonomous policy, and finally a summary and
   explicit confirmation. A supplied exact choice may prefill its question;
   never infer a missing one. Autonomous may use only entries marked automatic;
   it does not authorize an undeclared or scope-changing choice. Until the
   confirmation, do not compile, claim a repository, register a package or
   create a Run.
3. For a selected workflow, read all listed inputs, require every required
   value and ask only for values that are missing; optional values are passed
   only when the developer supplies them. After the one confirmation invoke
   exactly
   ` + "`PRIFLY_BIN --project \"$authority_root\" project start --repository \"$PWD\" --launch ID --host {{host}} --brief FILE --workspace worktree|checkout`" + `
   plus the selected ` + "`--package-profile`" + `, ` + "`--decision-policy`" + ` and repeatable
   ` + "`--preflight-answer ID=JSON`" + ` values, and the questionnaire's
   ` + "`--expected-decision-catalog-digest`" + `, with normal ` + "`--input`" + ` or ` + "`--input-ref`" + ` bindings. This command seals the
   declared package and drives only to the first honest handoff; it does not
   start a model, provider or background agent.
4. For every outstanding session task, read its pinned skill and sealed
   context from ` + "`workspace`" + `. Treat ` + "`decision_sheet`" + ` and
   ` + "`decision_context`" + ` as exact choices already made by the developer:
   carry applicable values into the skill invocation and never ask the same
   declared question again. A package profile is part of the sheet; follow the
   pinned package instructions for its argument form. For a workspace-write task, make repository
   changes only in ` + "`repository_workspace`" + `; never put context or outputs there.
   Submit the typed result, then drive the Run. When two reviewer tasks
   are present, handle both; use separate agent sessions only when the host
   platform actually provides them.
5. Continue until the Run completes. When ` + "`run next RUN_ID`" + ` says
   ` + "`waiting_decision`" + `, read ` + "`run decisions RUN_ID`" + `, ask the one declared
   question, then call ` + "`run decision RUN_ID answer --decision ID --request-digest DIGEST --expected-run-version N --value JSON`" + `
   with the exact values from that read, and resume the same session task. Never treat a skill's native question as a Pri-Fly decision
   unless it arrived through that protocol. Other questions declared by the
   workflow, such as accepted improvements or another bounded batch, are for
   the developer; successful exits are silent. A gate's suggested next action is never an
   automatic command. TaskInput is a local, provider-neutral intake boundary,
   not a GitLab/GitHub/Jira adapter: do not claim automatic tracker reading or
   edit the external issue unless the developer
   separately asks for that action.
`

// projectPreviousRunnerSkillTemplate is the exact runner emitted before the
// decision questionnaire. It remains here solely so update can recognize it;
// init never writes it again.
const projectPreviousRunnerSkillTemplate = `---
name: prifly-run
description: Start and host one declared Pri-Fly project workflow.
---

# Pri-Fly project host

You are the host of the Pri-Fly run. Do not ask the developer to operate
Pri-Fly's internal session protocol: do that work yourself and ask the
developer only at the workflow's declared decision points.

1. Read .prifly/local.yaml to find authority_root and prifly_executable. Use
   that exact executable as PRIFLY_BIN; do not assume prifly is on PATH. List
   available launches with PRIFLY_BIN project workflows --repository "$PWD"
   --json. If the developer did not name one exact launch ID, show this list
   and wait for a choice. Never infer a default from the task wording.
2. This host is {{host}}. Do not read skills from another host directory or
   infer host from directories on disk. Before starting any selected launch,
   always ask the developer one question: worktree or checkout? If the request
   already states one of those exact words, use it. Otherwise wait: do not
   compile, claim a repository, register a package or create a Run.
3. For a selected workflow, read all listed inputs, require every required
   value and ask only for values that are missing; optional values are passed
   only when the developer supplies them. Then invoke exactly
   ` + "`PRIFLY_BIN --project \"$authority_root\" project start --repository \"$PWD\" --launch ID --host {{host}} --brief FILE --workspace worktree|checkout`" + `
   with normal ` + "`--input`" + ` or ` + "`--input-ref`" + ` bindings. This command seals the
   declared package and drives only to the first honest handoff; it does not
   start a model, provider or background agent.
4. For every outstanding session task, read its pinned skill and sealed
   context from ` + "`workspace`" + `. For a workspace-write task, make repository
   changes only in ` + "`repository_workspace`" + `; never put context or outputs there.
   Fill every output slot the task does not close itself: write the bytes to
   the path ` + "`context.json`" + ` gives that port, then report it under
   ` + "`outputs`" + ` with the ` + "`artifact_id`" + ` and ` + "`revision`" + ` that same file gives
   and a ` + "`digest`" + ` of the bytes you wrote. Pri-Fly seals those bytes itself;
   never invent an artifact identity and never report a port you did not fill.
   A port bound to a workspace tree is filled by Pri-Fly, not by you.
   Submit the typed result, then drive the Run. When two reviewer tasks
   are present, handle both; use separate agent sessions only when the host
   platform actually provides them.
5. Continue until the Run completes. Questions declared by the workflow, such
   as accepted improvements or another bounded batch, are for the developer;
   successful exits are silent. A gate's suggested next action is never an
   automatic command. TaskInput is a local, provider-neutral intake boundary,
   not a GitLab/GitHub/Jira adapter: do not claim automatic tracker reading or
   edit the external issue unless the developer
   separately asks for that action.
`

const projectCodexQuestionInstructions = `

## Native developer decisions

This section controls how you present every developer question above. For a
known finite decision, use ` + "`request_user_input`" + ` when that tool is available.
Do not imitate buttons in Markdown. Ask one dependent decision at a time,
offer only mutually exclusive real options, identify the recommended option
and describe the consequence of each option. In particular, use it to select
a launch, worktree or checkout, package profile, declared preflight choices
and attended or autonomous policy before any compilation, claim, package
registration or Run creation.

For a known finite set larger than the tool accepts, present deterministic
pages with native navigation and refusal; do not hide an option or promote a
recommendation to a default. If the native tool is unavailable, ask one
explicit text question and wait without mutation. RunBrief text, a file path
and arbitrary JSON or text input remain ordinary free-form input.
`

const projectClaudeQuestionInstructions = `

## Native developer decisions

This section controls how you present every developer question above. For a
known finite decision, use ` + "`AskUserQuestion`" + ` when that tool is available.
Do not imitate buttons in Markdown. Ask one dependent decision at a time,
offer only mutually exclusive real options, identify the recommended option
and describe the consequence of each option. In particular, use it to select
a launch, worktree or checkout, package profile, declared preflight choices
and attended or autonomous policy before any compilation, claim, package
registration or Run creation.

For a known finite set larger than the tool accepts, present deterministic
pages with native navigation and refusal; do not hide an option or promote a
recommendation to a default. If the native tool is unavailable, ask one
explicit text question and wait without mutation. RunBrief text, a file path
and arbitrary JSON or text input remain ordinary free-form input.
`

const projectDecisionBridgeInstructions = `

## Compatible runtime decisions

Only a pinned package adapter that names one exact declared runtime decision
may turn that question into a Pri-Fly decision. When it instructs you to do
so, read the current session task and call:

` + "`PRIFLY_BIN --project \"$authority_root\" run decision RUN_ID request --attempt ATTEMPT_ID --envelope-digest ENVELOPE_DIGEST --decision ID --expected-run-version RUN_VERSION`" + `.

Those values come verbatim from that task. Then read ` + "`run decisions RUN_ID`" + `.
If the Run waits, ask the declared question and use the normal
` + "`run decision RUN_ID answer ...`" + ` flow; if an autonomous policy applies the
recommendation, re-read the redelivered task. Do not send a request for a raw
native skill question unless the pinned adapter supplied its exact declared ID.
`

const projectTimedDecisionBridgeInstructions = `

## Compatible runtime decisions

Only a pinned package adapter that names one exact declared runtime decision
may turn that question into a Pri-Fly decision. Read the current session task;
use its exact Attempt, envelope digest, declared decision ID and Run version:

` + "`PRIFLY_BIN --project \"$authority_root\" run decision RUN_ID request --attempt ATTEMPT_ID --envelope-digest ENVELOPE_DIGEST --decision ID --expected-run-version RUN_VERSION`" + `.

For assisted-session/6 add ` + "`--yield-execution`" + `. This explicitly sends
DecisionRequest/2 with yield_execution:true: after acceptance, stop using that
delivery. Do not write more files, submit its result, or claim an unknown
in-flight effect is finished. This is cooperative transfer of control, not
physical suspension of an external process. The runtime may refuse an unsafe
transfer; report its actual reason instead of claiming to have paused.
For legacy assisted tasks omit the flag; their original absolute deadline
still includes time spent waiting for a person.

Read ` + "`run decisions RUN_ID`" + `. Ask only an unanswered pending declaration,
using its pinned description and choices. If the policy or a preanswer already
supplied a value, preserve it without another question. After an accepted
answer or automatic choice, call ` + "`run drive RUN_ID`" + `, then
` + "`run next RUN_ID`" + `; obtain ` + "`session task --run RUN_ID --all`" + ` only for
currently available handoffs. Never assume that saving an answer itself
created a delivery or replenished time. Do not submit a request for a raw
native skill question unless its pinned adapter supplied the declared ID;
Pri-Fly does not intercept native questions automatically.
`

const projectCatalogInstructions = `

## Finding and installing a workflow

When the developer explicitly asks to find or install a workflow, run
` + "`PRIFLY_BIN project workflows search [QUERY] --json`" + ` (add
` + "`--catalog URL`" + ` only when the developer names another catalog) and
present its categories and entries as one native finite question. After an
explicit choice invoke exactly
` + "`PRIFLY_BIN project workflows add NAME --repository \"$PWD\" --json`" + `
(` + "`add URL`" + ` for a repository the developer named), then ask the
developer to review and commit the .prifly changes. Never install without a
choice, never treat a search result as a request to install, and never start
a Run as part of installing: nothing is sealed, trusted or executed until
project start.
`

const projectPreviousCodexQuestionInstructions = `

## Native developer decisions

This section controls how you present every developer question above. For a
known finite decision, use ` + "`request_user_input`" + ` when that tool is available.
Do not imitate buttons in Markdown. Ask one dependent decision at a time,
offer only mutually exclusive real options, identify the recommended option
and describe the consequence of each option. In particular, use it to select
a launch and to select worktree or checkout before any compilation, claim,
package registration or Run creation.

For a known finite set larger than the tool accepts, present deterministic
pages with native navigation and refusal; do not hide an option or promote a
recommendation to a default. If the native tool is unavailable, ask one
explicit text question and wait without mutation. RunBrief text, a file path
and arbitrary JSON or text input remain ordinary free-form input.
`

const projectPreviousClaudeQuestionInstructions = `

## Native developer decisions

This section controls how you present every developer question above. For a
known finite decision, use ` + "`AskUserQuestion`" + ` when that tool is available.
Do not imitate buttons in Markdown. Ask one dependent decision at a time,
offer only mutually exclusive real options, identify the recommended option
and describe the consequence of each option. In particular, use it to select
a launch and to select worktree or checkout before any compilation, claim,
package registration or Run creation.

For a known finite set larger than the tool accepts, present deterministic
pages with native navigation and refusal; do not hide an option or promote a
recommendation to a default. If the native tool is unavailable, ask one
explicit text question and wait without mutation. RunBrief text, a file path
and arbitrary JSON or text input remain ordinary free-form input.
`

const projectNeutralQuestionInstructions = `

## Native developer decisions

For each applicable finite choice, use ` + "`{{question_tool}}`" + ` when available,
not Markdown buttons. Ask one dependent decision at a time, keep the real
mutually exclusive options, and explain the recommendation's consequence.
Do not turn a recommendation into a default. For larger sets use deterministic
pages with navigation and refusal, without hiding choices. If the tool is
unavailable, ask one explicit text question and wait without mutation.
RunBrief text, file paths and arbitrary JSON/text values remain free-form.
Only ask worktree/checkout for required Git work and package-specific choices
that the questionnaire actually declares. A native answer is not itself a
Pri-Fly decision record or technical proof of an independent human identity.
`

const projectNeutralCatalogInstructions = `

## Finding and installing a workflow

Only when the developer explicitly asks, run
` + "`PRIFLY_BIN project workflows search [QUERY] --json`" + `, with ` + "`--catalog URL`" + `
only for a catalog they named. Present the categories and entries as a finite
native choice. After their explicit choice call
` + "`PRIFLY_BIN project workflows add NAME --repository \"$PWD\" --json`" + `
(or ` + "`add URL`" + ` for their named repository), and ask them to review the shared
.prifly changes. Search results are not installation requests. Installation
does not seal, trust or execute the package; starting is a separate request.
`

type projectProfileInit struct {
	SchemaVersion string `json:"schema_version"`
	Repository    string `json:"repository"`
	Profile       string `json:"profile"`
	AuthorityRoot string `json:"authority_root"`
	// MissingHosts are declared hosts whose runner this clone does not hold.
	// Named rather than refused: the profile is shared and the runners are not.
	MissingHosts []string `json:"missing_hosts,omitempty"`
}

type projectProfile struct {
	WorktreeNaming  *projectWorktreeNaming
	SchemaVersion   string
	Title           string
	HostSkillsRoots map[string]string
	Packages        map[string]projectPackage
	Launches        map[string]projectLaunch
}

type projectHost struct {
	ID         string
	SkillsRoot string
}

var projectHosts = []projectHost{
	{ID: "codex-cli", SkillsRoot: ".codex/skills"},
	{ID: "codex-app", SkillsRoot: ".agents/skills"},
	{ID: "claude-code", SkillsRoot: ".claude/skills"},
}

type projectPackage struct {
	Source string
	Origin *projectWorkflowOrigin
}

type projectLaunch struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Kind        string `json:"kind"`
	Workflow    string `json:"workflow"`
	// Workspace is the project's standing choice of worktree or checkout for
	// this launch: a decision the owner made once, not a question at every
	// start. --workspace still overrides it for one Run.
	Workspace string `json:"workspace,omitempty"`
	// Preflight is a project program project start runs before it takes
	// anything; a non-zero exit refuses the launch with the program's output.
	Preflight *projectLaunchPreflight `json:"preflight,omitempty"`
}

type projectWorkflowList struct {
	SchemaVersion string                `json:"schema_version"`
	Repository    string                `json:"repository"`
	Launches      []projectLaunchDetail `json:"launches"`
}

type projectLaunchDetail struct {
	ID          string               `json:"id"`
	Title       string               `json:"title"`
	Description string               `json:"description"`
	Kind        string               `json:"kind"`
	Source      string               `json:"source"`
	Inputs      []projectLaunchInput `json:"inputs"`
}

type projectLaunchInput struct {
	Name        string `json:"name"`
	Required    bool   `json:"required"`
	Format      string `json:"format"`
	Description string `json:"description,omitempty"`
	Configured  bool   `json:"-"`
}

type projectQuestionnaireProfile = projectwire.QuestionnaireProfile
type projectQuestionnaire = projectwire.Questionnaire

func (c *cli) projectCommand(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return operationError("project", args)
	}
	switch args[0] {
	case "epic":
		return c.projectEpic(ctx, args[1:])
	case "schema-migration":
		return c.projectSchemaMigration(ctx, args[1:])
	case "queue":
		return c.projectQueue(ctx, args[1:])
	case "init":
		return c.projectInit(ctx, args[1:])
	case "workflows":
		return c.projectWorkflows(ctx, args[1:])
	case "questionnaire":
		return c.projectQuestionnaire(ctx, args[1:])
	case "compile":
		return c.projectCompile(ctx, args[1:])
	case "start":
		return c.projectStart(ctx, args[1:])
	case "continue":
		return c.projectContinue(ctx, args[1:])
	case "recover":
		return c.projectRecover(ctx, args[1:])
	case "extend":
		return c.projectExtend(ctx, args[1:])
	case "local":
		return c.projectLocal(args[1:])
	case "runners":
		return c.projectRunners(ctx, args[1:])
	default:
		return operationError("project", args)
	}
}

// projectLocal edits machine-only executable choices, never the shared graph
// or the authority chosen by project init.
func (c *cli) projectLocal(args []string) error {
	if len(args) == 0 || args[0] != "set" {
		return usageError("project local requires set --executable PATH, --allow-executable NAME=PATH or --env NAME=VALUE [--repository DIR]")
	}
	f := flags("project local set")
	repository := f.String("repository", ".", "directory that owns the shared Pri-Fly profile")
	executable := f.String("executable", "", "absolute path to the prifly binary this machine runs")
	var allowed, environment stringsFlag
	f.Var(&allowed, "allow-executable", "allow a local executable NAME=/absolute/path (repeatable)")
	f.Var(&environment, "env", "environment for this machine's programs NAME=VALUE (repeatable); PATH, APP_ENV and the like live here, never in the shared package")
	var environmentFrom, modelProfiles stringsFlag
	f.Var(&modelProfiles, "model-profile", "what a declared profile name means on this machine: \"HOST NAME key=value\" (repeatable); the value is handed to the host, never read here")
	f.Var(&environmentFrom, "env-from", "environment read at run time NAME=env:VAR, NAME=file:/path or NAME=dotenv:/path:KEY (repeatable); the value is never written here and never printed")
	if err := parse(f, args[1:]); err != nil {
		return err
	}
	if *executable == "" && len(allowed) == 0 && len(environment) == 0 && len(environmentFrom) == 0 && len(modelProfiles) == 0 {
		return usageError("project local set requires --executable PATH, --allow-executable NAME=PATH, --env NAME=VALUE, --env-from NAME=SOURCE or --model-profile \"HOST NAME key=value\"")
	}
	if *executable != "" && !filepath.IsAbs(*executable) {
		return refusal("project_local_executable_relative", "--executable needs an absolute path; received "+strconv.Quote(*executable))
	}
	root, err := projectRoot(context.Background(), *repository)
	if err != nil {
		return err
	}
	current, _, _, err := readProjectLocalExecution(root)
	if err != nil {
		return err
	}
	if len(allowed) != 0 || len(environment) != 0 || len(environmentFrom) != 0 || len(modelProfiles) != 0 {
		return c.projectLocalAllowExecutables(root, current, *executable, allowed, environment, environmentFrom, modelProfiles)
	}
	lines := strings.Split(string(current), "\n")
	replaced := false
	for i, line := range lines {
		if !strings.HasPrefix(strings.TrimSpace(line), "prifly_executable:") {
			continue
		}
		if replaced {
			return refusal("project_local_invalid", ".prifly/local.yaml names prifly_executable more than once")
		}
		lines[i], replaced = "prifly_executable: "+strconv.Quote(*executable), true
	}
	if !replaced {
		return refusal("project_local_invalid", ".prifly/local.yaml does not name prifly_executable")
	}
	updated := strings.Join(lines, "\n")
	if _, err := c.replaceProjectLocal(root, []byte(updated)); err != nil {
		return err
	}
	return c.emit(map[string]any{"schema_version": "prifly-project-local/1", "repository": root, "prifly_executable": *executable})
}

func (c *cli) projectRunners(ctx context.Context, args []string) error {
	if len(args) == 0 || (args[0] != "update" && args[0] != "add") {
		return usageError("project runners requires update or add --host NAME --repository DIR")
	}
	f := flags("project runners " + args[0])
	repository := f.String("repository", ".", "directory that owns the shared Pri-Fly profile")
	var hostIDs stringsFlag
	f.Var(&hostIDs, "host", "supported host to attach (repeatable, add only)")
	checked := f.Bool("check", false, "with update: answer what would be replaced and write nothing")
	if err := parse(f, args[1:]); err != nil {
		return err
	}
	check := *checked
	if check && args[0] != "update" {
		return usageError("project runners add does not accept --check")
	}
	root, err := projectRoot(ctx, *repository)
	if err != nil {
		return err
	}
	profile, err := readProjectProfile(root)
	if err != nil {
		return err
	}
	if args[0] == "add" {
		if len(hostIDs) == 0 {
			return usageError("project runners add requires --host NAME")
		}
		return c.projectAddRunners(root, profile, hostIDs)
	}
	if len(hostIDs) != 0 {
		return usageError("project runners update does not accept --host; it updates declared hosts only")
	}
	if check {
		updated, missing, err := checkProjectRunnerUpdates(root, profile.hosts()...)
		if err != nil {
			return err
		}
		return c.emit(map[string]any{"schema_version": "project-runners-update/1", "repository": root, "updated_hosts": updated, "missing_hosts": missing, "checked": true})
	}
	updated, missing, err := updateProjectRunners(root, profile.hosts()...)
	if err != nil {
		return err
	}
	return c.emit(map[string]any{"schema_version": "project-runners-update/1", "repository": root, "updated_hosts": updated, "missing_hosts": missing})
}

func (c *cli) projectAddRunners(root string, profile projectProfile, ids []string) error {
	hosts, err := projectSelectedHosts(ids)
	if err != nil {
		return err
	}
	missing := make([]projectHost, 0, len(hosts))
	create := make([]projectHost, 0, len(hosts))
	for _, host := range hosts {
		// A host the profile already declares still needs its runner written
		// when this clone does not hold the file: that is precisely what this
		// command is for, and refusing over the absence left no command able
		// to create it.
		if _, exists := profile.HostSkillsRoots[host.ID]; exists {
			absent, err := checkExistingProjectRunners(root, host)
			if err != nil {
				return err
			}
			if len(absent) != 0 {
				create = append(create, host)
			}
		} else {
			missing = append(missing, host)
		}
	}
	if err := checkProjectRunners(root, missing...); err != nil {
		return err
	}
	added := make([]string, 0, len(missing)+len(create))
	// A declared host whose file this clone lacks needs the file and no
	// profile edit: the declaration is already in the shared YAML.
	if len(create) != 0 {
		if err := writeProjectRunners(root, create...); err != nil {
			return err
		}
		for _, host := range create {
			added = append(added, host.ID)
		}
	}
	if len(missing) != 0 {
		document, err := readProjectProfileNode(root)
		if err != nil {
			return err
		}
		hostsNode := projectMappingValue(document.Content[0], "hosts")
		if hostsNode == nil {
			hostsNode = projectMappingNode()
			projectMappingSet(document.Content[0], "hosts", hostsNode)
		}
		for _, host := range missing {
			projectMappingSet(hostsNode, host.ID, projectScalarNode(host.SkillsRoot))
			added = append(added, host.ID)
		}
		if err := writeProjectRunners(root, missing...); err != nil {
			return err
		}
		if err := writeProjectProfileNode(root, document); err != nil {
			return err
		}
	}
	slices.Sort(added)
	return c.emit(map[string]any{"schema_version": "project-runners-add/1", "repository": root, "added_hosts": added})
}

func (c *cli) projectQuestionnaire(ctx context.Context, args []string) error {
	if index := slices.Index(args, "--prepare"); index >= 0 {
		return c.projectPrepareAndStart(ctx, slices.Delete(slices.Clone(args), index, index+1), projectStartOptions{prepare: true})
	}
	f := flags("project questionnaire")
	queueFlags := projectQueueFlags(f)
	repository := f.String("repository", ".", "directory that owns the shared Pri-Fly profile")
	name := f.String("package", "", "named package from project.yaml")
	launchID := f.String("launch", "", "declared launch ID from project.yaml")
	selectedProfile := f.String("package-profile", "", "per-Run package profile")
	policy := f.String("decision-policy", "", "attended or autonomous declared-decision policy; unnamed, the project's answers.decision_policy in extend.yaml, then attended")
	expectedCatalog := f.String("expected-decision-catalog-digest", "", "catalog from the preceding questionnaire")
	// --prepare requires a host and the read-only form selects none; a host
	// re-reading the questionnaire with the flags it already holds was refused
	// for the one flag the other form demands.
	f.String("host", "", "accepted for symmetry with --prepare; the read-only questionnaire selects no host")
	var answers, runtimeAnswers stringsFlag
	f.Var(&answers, "preflight-answer", "declared preflight decision ID=JSON")
	f.Var(&runtimeAnswers, "runtime-answer", "optional runtime preanswer ID=JSON")
	if err := parse(f, args); err != nil {
		return err
	}
	if err := queueFlags.validate(); err != nil {
		return err
	}
	if (*name == "" && *launchID == "") || (*name != "" && *launchID != "") {
		return usageError("project questionnaire requires exactly one of --package or --launch")
	}
	root, err := projectRoot(ctx, *repository)
	if err != nil {
		return err
	}
	profile, err := readProjectProfile(root)
	if err != nil {
		return err
	}
	if queueFlags.present() {
		if err := c.projectAuthority(root, profile); err != nil {
			return err
		}
		reader, err := prifly.Open(c.project, true)
		if err != nil {
			return err
		}
		_, _, resolveErr := queueFlags.resolve(ctx, reader)
		reader.Close()
		if resolveErr != nil {
			return resolveErr
		}
	}
	if *launchID != "" {
		launch, exists := profile.Launches[*launchID]
		if !exists || launch.Kind != "workflow" {
			return refusal("project_start_unknown_launch", *launchID)
		}
		*name, err = profile.packageForLaunch(root, launch)
		if err != nil {
			return err
		}
	}
	pkg, exists := profile.Packages[*name]
	if !exists {
		return refusal("project_compile_unknown_package", *name)
	}
	folder, err := projectPackageSourceLocation(root, pkg.Source)
	if err != nil {
		return err
	}
	source, err := readProjectWorkflowFolder(root, folder)
	if err != nil {
		return err
	}
	profiles := make([]projectQuestionnaireProfile, 0, len(source.Profiles))
	for id := range source.Profiles {
		profiles = append(profiles, projectQuestionnaireProfile{ID: id, Default: id == source.DefaultProfile})
	}
	sort.Slice(profiles, func(left, right int) bool { return profiles[left].ID < profiles[right].ID })
	selection, err := projectDecisionPreflight(root, profile, *name, *selectedProfile, *policy, answers, runtimeAnswers, false)
	if err != nil {
		return err
	}
	if *expectedCatalog != "" && *expectedCatalog != selection.Sheet.CatalogDigest {
		return refusal("project_start_stale_decision_catalog", "questionnaire differs from the current project catalog")
	}
	result := projectQuestionnaire{SchemaVersion: "project-questionnaire/4", Repository: root, Package: flow.Ref{ID: source.ID, Version: source.Version}, Profiles: profiles, Preflight: []prifly.DecisionDefinition{}, Runtime: []prifly.DecisionDefinition{}, CatalogDigest: selection.Sheet.CatalogDigest, DecisionSheet: selection.Sheet, DecisionStates: projectDecisionStates(selection), KnownQuestionsOnly: true}
	if *launchID != "" {
		result.Workspace = profile.Launches[*launchID].Workspace
	}
	if profile.SchemaVersion == projectOwnedNamingProfileVersion && profile.WorktreeNaming.owned() {
		result.SchemaVersion = "project-questionnaire/5"
		result.NamingInputs = map[string]projectwire.NamingInputRequirement{}
		for name, input := range profile.WorktreeNaming.Inputs {
			result.NamingInputs[name] = projectwire.NamingInputRequirement{SchemaPath: input.Schema, RequiredWhen: "git_workspace_worktree"}
		}
	}
	result.ProjectProfileVersion = profile.SchemaVersion
	for index, state := range result.DecisionStates {
		if state.Applicability == "inactive" {
			continue
		}
		definition := selection.Catalog.Decisions[index]
		if definition.Phase == "preflight" {
			result.Preflight = append(result.Preflight, definition)
		} else {
			result.Runtime = append(result.Runtime, definition)
		}
	}
	return c.emit(result)
}

func (c *cli) projectInit(ctx context.Context, args []string) error {
	f := flags("project init")
	repository := f.String("repository", ".", "directory that owns the shared Pri-Fly profile")
	stateRoot := f.String("state-root", "", "machine-local authority root outside the repository")
	var hostIDs stringsFlag
	f.Var(&hostIDs, "host", "supported host to attach to a new profile (repeatable)")
	if err := parse(f, args); err != nil {
		return err
	}
	hosts, err := projectSelectedHosts(hostIDs)
	if err != nil {
		return err
	}
	root, err := projectRoot(ctx, *repository)
	if err != nil {
		return err
	}
	localPath := filepath.Join(root, ".prifly", "local.yaml")
	reuseLocal := false
	if _, err := os.Lstat(localPath); err == nil {
		_, localAuthority, _, err := readProjectLocalExecution(root)
		if err != nil {
			return err
		}
		if *stateRoot == "" {
			*stateRoot = localAuthority
		}
		requested, err := canonicalProjectPath(*stateRoot)
		if err != nil {
			return err
		}
		if requested != localAuthority {
			return refusal("project_local_conflict", "existing .prifly/local.yaml points to a different Authority")
		}
		// Keep an author's machine settings when rebuilding an empty Authority
		// after reset. Do not overwrite or attach to an existing installation.
		for _, marker := range []string{".prifly/installation.json", ".prifly/state/state.sqlite3"} {
			if _, err := os.Lstat(filepath.Join(requested, marker)); !errors.Is(err, fs.ErrNotExist) {
				return refusal("project_local_conflict", "existing .prifly/local.yaml was not overwritten")
			}
		}
		reuseLocal = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if *stateRoot == "" {
		*stateRoot, err = defaultProjectAuthorityRoot(root)
		if err != nil {
			return err
		}
	}
	authority, err := canonicalProjectPath(*stateRoot)
	if err != nil {
		return err
	}
	executable, err := projectExecutable()
	if err != nil {
		return err
	}
	if projectPathsOverlap(root, authority) {
		return refusal("unsafe_authority_root", "local authority data must be outside the repository")
	}
	profile := filepath.Join(root, ".prifly")
	existing, missingRunners, err := existingProjectProfile(root, profile)
	if err != nil {
		return err
	}
	if existing {
		// A named host the profile already declares is the developer saying
		// which machine this is, not an attempt to attach a second one. Only
		// a host the profile does not declare is a conflict, and only there
		// does the hint about runners add describe what to do next.
		if err := checkNamedProfileHosts(root, hostIDs, missingRunners); err != nil {
			return err
		}
	} else {
		if err := checkProjectRunners(root, hosts...); err != nil {
			return err
		}
	}
	registration, err := lockAuthorityRegistration()
	if err != nil {
		return err
	}
	defer registration.Close()
	if err := ensureProjectAuthority(authority); err != nil {
		return err
	}
	// Registered at creation, not at the first start: the monitor discovers
	// from the registry alone now, and an authority that was initialised and
	// never started would otherwise be invisible to it.
	if err := registerMonitorRoot(authority); err != nil {
		return err
	}
	if existing {
		if !reuseLocal {
			if err := writeProjectLocal(profile, authority, executable); err != nil {
				return err
			}
		}
	} else {
		if err := writeProjectProfile(profile, authority, executable, hosts...); err != nil {
			return err
		}
		if err := writeProjectRunners(root, hosts...); err != nil {
			return err
		}
	}
	return c.emit(projectProfileInit{SchemaVersion: "project-profile-init/1", Repository: root, Profile: profile, AuthorityRoot: authority, MissingHosts: missingRunners})
}

// checkNamedProfileHosts answers whether an existing profile can be joined
// under the hosts this call named. A declared host whose runner this clone
// does not hold is refused by the name of the command that writes it: init
// never writes runners, so proceeding would report a host that is not there.
func checkNamedProfileHosts(root string, ids []string, missingRunners []string) error {
	if len(ids) == 0 {
		return nil
	}
	profile, err := readProjectProfile(root)
	if err != nil {
		return err
	}
	undeclared := make([]string, 0, len(ids))
	absent := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, declared := profile.HostSkillsRoots[id]; !declared {
			undeclared = append(undeclared, id)
			continue
		}
		if slices.Contains(missingRunners, id) {
			absent = append(absent, id)
		}
	}
	if len(undeclared) != 0 {
		return &prifly.Fault{Code: "project_profile_conflict", Message: "this profile does not declare " + strings.Join(undeclared, ", ") + "; attach the host with project runners add --host NAME, or run project init without --host to create only the local configuration"}
	}
	if len(absent) != 0 {
		return &prifly.Fault{Code: "project_runner_missing", Message: "this clone does not hold the runner of " + strings.Join(absent, ", ") + "; write it with project runners add --host NAME, or run project init without --host to create only the local configuration"}
	}
	return nil
}

func (c *cli) projectWorkflows(ctx context.Context, args []string) error {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return c.projectWorkflowsCommand(ctx, args)
	}
	f := flags("project workflows")
	repository := f.String("repository", ".", "directory that owns the shared Pri-Fly profile")
	if err := parse(f, args); err != nil {
		return err
	}
	root, err := projectRoot(ctx, *repository)
	if err != nil {
		return err
	}
	profile, err := readProjectProfile(root)
	if err != nil {
		return err
	}
	launches, err := profile.launchDetails(root)
	if err != nil {
		return err
	}
	return c.emit(projectWorkflowList{SchemaVersion: "project-workflows/1", Repository: root, Launches: launches})
}

type projectWorkflowExtension struct {
	UnifiedPoint *projectUnifiedPoint `json:",omitempty"`

	Composed       bool                     `json:",omitempty"`
	Source         string                   `json:",omitempty"`
	Selector       string                   `json:",omitempty"`
	Group          *projectCompositionGroup `json:",omitempty"`
	StageID        string                   `json:",omitempty"`
	Bindings       map[string]any           `json:",omitempty"`
	Point          string                   `json:",omitempty"`
	OutputBindings map[string]string        `json:",omitempty"`
	Enabled        *bool                    `json:",omitempty"`
	ResolvedPoint  *projectExtensionPoint   `json:"-"`
	Call           string                   `json:",omitempty"`
	InputBindings  map[string]string        `json:",omitempty"`
	OnError        string                   `json:",omitempty"`
	ID             string
	Workflow       string
	From           string
	To             string
	Step           string
	On             map[string]string
	// Absent stays absent in the b1 build key: an insertion that declares no
	// impossible verdict seals exactly the bytes it sealed before the field
	// existed, while declaring one is a different input and a different key.
	ImpossibleVerdicts []string `json:",omitempty"`
	// One binding, not a binding model: the inserted step reads the artifact a
	// preceding step already sealed instead of having it retyped into every
	// prompt. Absent stays absent in the build key for the same reason.
	Input      string `json:",omitempty"`
	InputStage string `json:",omitempty"`
	InputPort  string `json:",omitempty"`
}

// The same expression a workflow stage writes, so the one form an author
// already knows is the one an insertion accepts.
const projectExtensionStageSource = "$stages."

type projectWorkflowOptions struct {
	Authoring  string `json:",omitempty"`
	Extensions []projectWorkflowExtension
	Settings   map[string]map[string]any
	Exclude    []string
	Profile    string
	Answers    projectWorkflowAnswers
	// ExecutionBindings are the project's programs for the steps its
	// extensions insert, keyed by the extension's short step name; the
	// package's own bindings live in its root workflow.yaml and stay there.
	// ModelProfiles is what the team decided a declared profile name means for
	// each host, by host and then by profile name. The values are opaque to
	// this tool: it checks their shape, hands them to the host and reads
	// nothing into them. A package is shared, so it carries entries for hosts
	// this project does not declare; those simply never apply.
	ModelProfiles     map[string]map[string]map[string]string
	ExecutionBindings map[string]any
	// References are the project's logical refs (core:adapter/local-process@2.0.0)
	// for the components it adds under project/, resolved from the inventory
	// at compile exactly as the package's own and reachable as {{name}}. A
	// project step needed the adapter's digest typed by hand from prifly
	// inventory, because extend.yaml had no references of its own.
	References map[string]string
	// Resources are the project's exclusive resources for this workflow: each
	// name with its limit and the root stages whose attempts hold it. Two Runs
	// of the project then run side by side without both running what the
	// project said may not overlap -- two test suites loading one machine.
	Resources map[string]projectResource
}

// projectWorkflowAnswers are the owner's standing answers to a package's
// declared decisions, read from extend.yaml beside profile: a decision the
// owner settled for the project is not a choice to make at every launch, and
// until 0.13.23 five of them lived in the operator's memory and a launcher's
// fixed flags. A flag still overrides each one, and every answer is validated
// against the catalog exactly as a flag is.
type projectWorkflowAnswers struct {
	DecisionPolicy string
	Preflight      map[string]json.RawMessage
	Runtime        map[string]json.RawMessage
}

// projectExtensionAnswersSource names where a standing answer came from in a
// refusal, so a reader edits extend.yaml rather than retyping a flag.
const projectExtensionAnswersSource = "extend.yaml answers"

// projectReadWorkflowAnswers reads the answers block of extend.yaml. Values
// are canonical JSON, the same form a flag carries, so the catalog validates
// both alike; which decisions exist is the catalog's business and is checked
// where flags are checked, not here.
func projectReadWorkflowAnswers(raw any) (projectWorkflowAnswers, error) {
	block, ok := raw.(map[string]any)
	if !ok || len(block) == 0 {
		return projectWorkflowAnswers{}, refusal("project_extension_invalid", "answers must be a non-empty object")
	}
	result := projectWorkflowAnswers{Preflight: map[string]json.RawMessage{}, Runtime: map[string]json.RawMessage{}}
	for key := range block {
		switch key {
		case "decision_policy", "preflight", "runtime":
		default:
			return projectWorkflowAnswers{}, refusal("project_extension_invalid", "answers has unknown field "+key+"; use decision_policy, preflight or runtime")
		}
	}
	if raw, exists := block["decision_policy"]; exists {
		policy, ok := raw.(string)
		if !ok || policy != "attended" && policy != "autonomous" {
			return projectWorkflowAnswers{}, refusal("project_extension_invalid", "answers.decision_policy must be attended or autonomous")
		}
		result.DecisionPolicy = policy
	}
	for _, phase := range []struct {
		name   string
		target map[string]json.RawMessage
	}{{"preflight", result.Preflight}, {"runtime", result.Runtime}} {
		raw, exists := block[phase.name]
		if !exists {
			continue
		}
		entries, ok := raw.(map[string]any)
		if !ok || len(entries) == 0 {
			return projectWorkflowAnswers{}, refusal("project_extension_invalid", "answers."+phase.name+" must be a non-empty object of ID: value")
		}
		for id, value := range entries {
			if !projectValueName.MatchString(id) || value == nil {
				return projectWorkflowAnswers{}, refusal("project_extension_invalid", "answers."+phase.name+" entries need a valid decision ID and a non-null value; got "+id)
			}
			encoded, err := json.Marshal(value)
			if err != nil {
				return projectWorkflowAnswers{}, refusal("project_extension_invalid", "answers."+phase.name+"."+id+": "+err.Error())
			}
			canonical, err := flow.Canonical(encoded)
			if err != nil {
				return projectWorkflowAnswers{}, refusal("project_extension_invalid", "answers."+phase.name+"."+id+": "+err.Error())
			}
			phase.target[id] = canonical
		}
	}
	return result, nil
}

func (c *cli) projectExtend(_ context.Context, args []string) error {
	f := flags("project extend")
	workflowPath := f.String("workflow", "", "compiled YAML workflow source")
	workflowID := f.String("workflow-id", "", "exact workflow ID named by extensions")
	extensionsPath := f.String("extensions", "", "YAML extension list")
	outputPath := f.String("output", "", "compiled workflow output")
	stepRefs := stringsFlag{}
	stepSources := stringsFlag{}
	f.Var(&stepRefs, "step-ref", "exact step reference NAME=JSON")
	f.Var(&stepSources, "step-source", "compiled step YAML NAME=FILE, read for the ports the insertion binds")
	if err := parse(f, args); err != nil {
		return err
	}
	if *workflowPath == "" || *workflowID == "" || *extensionsPath == "" || *outputPath == "" {
		return usageError("project extend requires --workflow, --workflow-id, --extensions and --output")
	}
	workflowBytes, err := readFile(*workflowPath, prifly.MaxDefinitionBytes)
	if err != nil {
		return err
	}
	format := strings.TrimPrefix(strings.ToLower(filepath.Ext(*workflowPath)), ".")
	machine, err := flow.WorkflowJSONBytes(workflowBytes, format)
	if err != nil {
		return refusal("project_extension_invalid_workflow", err.Error())
	}
	var workflow map[string]any
	if err := json.Unmarshal(machine, &workflow); err != nil {
		return refusal("project_extension_invalid_workflow", "workflow is not an object")
	}
	if id, _ := workflow["id"].(string); id != *workflowID {
		return refusal("project_extension_invalid_workflow", "--workflow-id does not match source")
	}
	extensionBytes, err := readFile(*extensionsPath, flow.MaxDocumentBytes)
	if err != nil {
		return err
	}
	extensions, err := parseProjectExtensions(extensionBytes)
	if err != nil {
		return err
	}
	refs, err := parseProjectExtensionRefs(stepRefs)
	if err != nil {
		return err
	}
	sources, err := parseProjectExtensionSources(stepSources)
	if err != nil {
		return err
	}
	// Both names are short folder names, never the full id written inside the
	// component; the refusal says which names exist so the difference is read
	// instead of guessed.
	known := make([]string, 0, len(refs))
	for name := range refs {
		known = append(known, name)
	}
	slices.Sort(known)
	for _, extension := range extensions {
		if extension.Point != "" {
			return refusal("project_extension_point_requires_package", "points require project compile and a package declaration")
		}
		if extension.Call != "" {
			return refusal("project_extension_call_requires_package", "call resolution requires the declared folder inventory; use project compile")
		}
		if workflowName := projectExtensionWorkflowName(*workflowID); extension.Workflow != workflowName {
			return refusal("project_extension_unknown_workflow", extension.Workflow+" (known: "+workflowName+")")
		}
		if _, exists := refs[extension.Step]; !exists {
			// An empty known list means no --step-ref reached the command at
			// all, and naming the step sends the reader to look for a typo in
			// the extension list they wrote correctly. The two flags are one
			// pair: the ref is written into the workflow, the source is the
			// file that ref is checked against.
			if len(refs) == 0 {
				return refusal("project_extension_missing_step_ref", "no --step-ref was supplied; every inserted step needs both --step-ref NAME=JSON, the sealed reference written into the workflow, and --step-source NAME=FILE, the file it is checked against")
			}
			return refusal("project_extension_unknown_step", extension.Step+" (known: "+strings.Join(known, ", ")+")")
		}
		if source, exists := sources[extension.Step]; !exists {
			return refusal("project_extension_missing_step_source", extension.Step)
		} else if err := projectExtensionStepInputs(source, extension.Input); err != nil {
			return err
		}
		if err := applyProjectExtension(workflow, extension, refs[extension.Step]); err != nil {
			return err
		}
	}
	output, err := json.MarshalIndent(workflow, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(*outputPath), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(*outputPath, append(output, '\n'), 0644); err != nil {
		return err
	}
	return c.emit(map[string]any{"schema_version": "project-extension/1", "workflow_id": *workflowID, "extensions": len(extensions)})
}

func parseProjectExtensions(data []byte) ([]projectWorkflowExtension, error) {
	options, err := parseProjectWorkflowOptions(data)
	if err != nil {
		return nil, err
	}
	if len(options.Settings) != 0 || len(options.Exclude) != 0 || options.Profile != "" {
		return nil, refusal("project_extension_invalid", "settings, exclude and profile require project compile")
	}
	return options.Extensions, nil
}

func parseProjectWorkflowOptions(data []byte) (projectWorkflowOptions, error) {
	value, err := flow.Parse(data, "yaml")
	if err != nil {
		return projectWorkflowOptions{}, refusal("project_extension_invalid", err.Error())
	}
	root, ok := value.(map[string]any)
	if !ok || len(root) == 0 {
		return projectWorkflowOptions{}, refusal("project_extension_invalid", "extend.yaml must be a non-empty object")
	}
	for key := range root {
		switch key {
		case "authoring", "extensions", "settings", "exclude", "profile", "answers", "execution_bindings", "references", "model_profiles", "resources":
		default:
			return projectWorkflowOptions{}, refusal("project_extension_invalid", "unknown field "+key)
		}
	}
	result := projectWorkflowOptions{Extensions: []projectWorkflowExtension{}, Settings: map[string]map[string]any{}, Exclude: []string{}}
	if raw, present := root["authoring"]; present {
		if raw != "prifly-extension/2" && raw != projectPointExtensionVersion && raw != projectCompositionExtensionVersion {
			return result, refusal("project_extension_unsupported_authoring", "authoring must select prifly-extension/2, prifly-extension/3 or prifly-extension/4")
		}
		result.Authoring = raw.(string)
		if result.Authoring == projectPointExtensionVersion {
			if err := projectValidatePointShape("extension-v4", root); err != nil {
				return result, err
			}
		}
	}
	if raw, exists := root["answers"]; exists {
		answers, err := projectReadWorkflowAnswers(raw)
		if err != nil {
			return projectWorkflowOptions{}, err
		}
		result.Answers = answers
	}
	if raw, exists := root["profile"]; exists {
		profile, ok := raw.(string)
		if !ok || !projectValueName.MatchString(profile) {
			return projectWorkflowOptions{}, refusal("project_extension_invalid", "profile must be a valid name")
		}
		result.Profile = profile
	}
	if raw, exists := root["settings"]; exists {
		settings, ok := raw.(map[string]any)
		if !ok {
			return projectWorkflowOptions{}, refusal("project_extension_invalid", "settings must be an object")
		}
		for workflow, rawInputs := range settings {
			if !projectValueName.MatchString(workflow) && !(result.Authoring == projectCompositionExtensionVersion && projectCompositionQualified(workflow)) {
				return projectWorkflowOptions{}, refusal("project_extension_invalid", "settings workflow must be a valid name")
			}
			inputs, ok := rawInputs.(map[string]any)
			if !ok || len(inputs) == 0 {
				return projectWorkflowOptions{}, refusal("project_extension_invalid", "settings "+workflow+" must be a non-empty object")
			}
			result.Settings[workflow] = inputs
		}
	}
	if raw, exists := root["model_profiles"]; exists {
		profiles, err := projectReadModelProfiles(raw)
		if err != nil {
			return projectWorkflowOptions{}, err
		}
		result.ModelProfiles = profiles
	}
	if raw, exists := root["resources"]; exists {
		resources, err := projectReadResources(raw, false)
		if err != nil {
			return projectWorkflowOptions{}, err
		}
		result.Resources = resources
	}
	if raw, exists := root["exclude"]; exists {
		items, ok := raw.([]any)
		if !ok {
			return projectWorkflowOptions{}, refusal("project_extension_invalid", "exclude must be a list")
		}
		seen := map[string]bool{}
		for index, item := range items {
			feature, ok := item.(string)
			if !ok || !projectValueName.MatchString(feature) || seen[feature] {
				return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("exclude/%d must be a unique valid name", index))
			}
			seen[feature] = true
			result.Exclude = append(result.Exclude, feature)
		}
	}
	raw, exists := root["extensions"]
	if !exists {
		if result.Authoring == "" {
			return result, nil
		}
		raw = []any{}
	}
	items, ok := raw.([]any)
	if !ok {
		return projectWorkflowOptions{}, refusal("project_extension_invalid", "extensions must be a list")
	}
	if result.Authoring == projectPointExtensionVersion && len(items) > 256 {
		return result, refusal("project_extension_point_invalid", "at most 256 extensions are allowed")
	}
	extensions := make([]projectWorkflowExtension, 0, len(items))
	seen := map[string]bool{}
	for index, item := range items {
		object, ok := item.(map[string]any)
		if !ok {
			return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d must be an object", index))
		}
		if _, pointEntry := object["point"]; pointEntry {
			if result.Authoring != projectPointExtensionVersion {
				return result, refusal("project_extension_unsupported_authoring", "point requires authoring: prifly-extension/4")
			}
			extension, err := projectParsePointExtension(object)
			if err != nil {
				return result, err
			}
			if seen[extension.ID] {
				return result, refusal("project_extension_invalid", "extension id must be unique")
			}
			seen[extension.ID] = true
			extensions = append(extensions, extension)
			continue
		}
		for key := range object {
			switch key {
			case "id", "workflow", "between", "step", "call", "on", "on_error", "impossible_verdicts", "input_bindings":
			default:
				return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d has unknown field %s", index, key))
			}
		}
		text := func(name string) (string, bool) { value, ok := object[name].(string); return value, ok && value != "" }
		extension := projectWorkflowExtension{Composed: result.Authoring == projectCompositionExtensionVersion}
		var okID, okWorkflow, okStep bool
		if extension.ID, okID = text("id"); !okID || seen[extension.ID] {
			return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d id must be unique and non-empty", index))
		}
		seen[extension.ID] = true
		if extension.Workflow, okWorkflow = text("workflow"); !okWorkflow {
			return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d workflow must be non-empty", index))
		}
		_, hasStep := object["step"]
		_, hasCall := object["call"]
		if hasStep == hasCall {
			return result, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d requires exactly one of step or call", index))
		}
		if hasCall {
			if result.Authoring == "" {
				return result, refusal("project_extension_unsupported_authoring", fmt.Sprintf("extensions/%d call requires authoring: prifly-extension/2", index))
			}
			var valid bool
			if extension.Call, valid = text("call"); !valid || !(projectValueName.MatchString(extension.Call) || extension.Composed && projectCompositionQualified(extension.Call)) {
				return result, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d call must name a local workflow", index))
			}
			if _, present := object["impossible_verdicts"]; present {
				return result, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d impossible_verdicts is step-only", index))
			}
		} else {
			if extension.Step, okStep = text("step"); !okStep {
				return result, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d step must be non-empty", index))
			}
		}
		if raw, present := object["on_error"]; present {
			target, valid := raw.(string)
			if !hasCall || !valid || target == "" {
				return result, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d on_error requires a call and a nonempty root stage", index))
			}
			extension.OnError = target
		}
		between, ok := object["between"].(map[string]any)
		if !ok || len(between) != 2 {
			return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d between requires from and to", index))
		}
		if extension.From, ok = between["from"].(string); !ok || extension.From == "" {
			return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d between.from must be non-empty", index))
		}
		if extension.To, ok = between["to"].(string); !ok || extension.To == "" {
			return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d between.to must be non-empty", index))
		}
		routes, ok := object["on"].(map[string]any)
		if !ok || len(routes) == 0 {
			return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d on must be a non-empty object", index))
		}
		extension.On = make(map[string]string, len(routes))
		for verdict, target := range routes {
			target, ok := target.(string)
			if verdict == "" || !ok || target == "" {
				return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d on routes must be non-empty strings", index))
			}
			extension.On[verdict] = target
		}
		// An inserted step answers for its verdicts like any other step stage,
		// so the insertion carries the same explicit "cannot happen here" list.
		// Declaring none is the ordinary case and the only one every extend.yaml
		// written before this field existed can be in: reading it as a list
		// without asking crashed the process on every one of them.
		declared, present := object["impossible_verdicts"]
		verdicts, isList := declared.([]any)
		if present && !isList {
			return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d impossible_verdicts must be a list of StepResult verdicts", index))
		}
		for _, verdict := range verdicts {
			name, ok := verdict.(string)
			if !ok || !slices.Contains(flow.StepVerdicts, name) {
				return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d impossible_verdicts must name StepResult verdicts", index))
			}
			extension.ImpossibleVerdicts = append(extension.ImpossibleVerdicts, name)
		}
		// The inserted step reads one output of a stage that has already run,
		// written exactly as a workflow stage writes it. Compilation checks the
		// binding like any authored one — that the producer ran on this path,
		// that it has that output, that the schemas agree — so nothing here
		// repeats it; this only reads the expression.
		if raw, declared := object["input_bindings"]; extension.Composed && declared {
			bindings, ok := raw.(map[string]any)
			if !ok || len(bindings) > 256 {
				return result, refusal("project_extension_invalid", "input_bindings must be an object with at most 256 ports")
			}
			extension.Bindings = bindings
			for port, value := range bindings {
				if port == "" {
					return result, refusal("project_extension_invalid", "empty input port")
				}
				switch value := value.(type) {
				case string:
					if !projectCompositionBindingExpression(value) {
						return result, refusal("project_extension_invalid", "invalid binding source: "+value)
					}
				case map[string]any:
					if len(value) == 0 {
						return result, refusal("project_extension_invalid", "empty typed binding")
					}
				default:
					return result, refusal("project_extension_invalid", "binding must be an expression or typed object")
				}
			}
		} else if extension.Call != "" {
			if raw, present := object["input_bindings"]; present {
				bindings, valid := raw.(map[string]any)
				if !valid || len(bindings) > 256 {
					return result, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d input_bindings must be an object with at most 256 ports", index))
				}
				extension.InputBindings = make(map[string]string, len(bindings))
				for port, rawSource := range bindings {
					expression, valid := rawSource.(string)
					if !valid || !(projectCallBindingExpression(expression) || extension.Composed && projectCompositionBindingExpression(expression)) || port == "" {
						return result, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d input_bindings.%s requires $stages.STAGE.PORT", index, port))
					}
					extension.InputBindings[port] = expression
				}
			}
		} else if raw, declared := object["input_bindings"]; declared && extension.Composed {
			bindings, ok := raw.(map[string]any)
			if !ok || len(bindings) > 256 {
				return result, refusal("project_extension_invalid", "input_bindings must be an object with at most 256 ports")
			}
			extension.InputBindings = map[string]string{}
			for port, rawExpression := range bindings {
				expression, ok := rawExpression.(string)
				if !ok || port == "" || !projectCompositionBindingExpression(expression) {
					return result, refusal("project_extension_invalid", "invalid input binding: "+port)
				}
				extension.InputBindings[port] = expression
			}
		} else if raw, declared := object["input_bindings"]; declared {
			bindings, ok := raw.(map[string]any)
			if !ok || len(bindings) != 1 {
				return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d input_bindings must declare exactly one input of the inserted step", index))
			}
			for port, rawSource := range bindings {
				source, isText := rawSource.(string)
				expression := strings.TrimPrefix(source, projectExtensionStageSource)
				separator := strings.LastIndex(expression, ".")
				if !isText || !strings.HasPrefix(source, projectExtensionStageSource) || separator <= 0 || separator == len(expression)-1 {
					return projectWorkflowOptions{}, refusal("project_extension_invalid", fmt.Sprintf("extensions/%d input_bindings %s must read a stage output written as %sSTAGE.PORT", index, port, projectExtensionStageSource))
				}
				extension.Input, extension.InputStage, extension.InputPort = port, expression[:separator], expression[separator+1:]
			}
		}
		extensions = append(extensions, extension)
	}
	result.Extensions = extensions
	if raw, exists := root["execution_bindings"]; exists {
		bindings, err := projectReadExtensionBindings(raw, result.Extensions, result.Authoring != "")
		if err != nil {
			return projectWorkflowOptions{}, err
		}
		result.ExecutionBindings = bindings
	}
	if raw, exists := root["references"]; exists {
		references, ok := raw.(map[string]any)
		if !ok || len(references) == 0 {
			return projectWorkflowOptions{}, refusal("project_extension_invalid", "references must be a non-empty object of NAME: logical ref")
		}
		result.References = map[string]string{}
		for name, rawLogical := range references {
			logical, ok := rawLogical.(string)
			if !projectValueName.MatchString(name) || !ok || logical == "" {
				return projectWorkflowOptions{}, refusal("project_extension_invalid", "references require valid names and logical refs such as core:adapter/local-process@2.0.0")
			}
			result.References[name] = logical
		}
	}
	return result, nil
}

// projectReadExtensionBindings reads the project's execution bindings for the
// steps its extensions insert. Until 0.13.24 a binding could be declared only
// in the package's root workflow.yaml, so a project's inserted step could be
// assisted and nothing else: its tests program needed an AI session to run it.
// Only an inserted step may be bound here -- a package's own program is the
// package's -- and the form, the allowed executable and --allow-execution are
// the ones a package binding uses; only the place of declaration is new.
func projectReadExtensionBindings(raw any, extensions []projectWorkflowExtension, allowCallClosure bool) (map[string]any, error) {
	block, ok := raw.(map[string]any)
	if !ok || len(block) == 0 {
		return nil, refusal("project_extension_invalid", "execution_bindings must be a non-empty object")
	}
	for key := range block {
		if key != "steps" {
			return nil, refusal("project_extension_invalid", "execution_bindings has unknown group "+key+"; only inserted steps are bound here")
		}
	}
	steps, ok := block["steps"].(map[string]any)
	if !ok || len(steps) == 0 {
		return nil, refusal("project_extension_invalid", "execution_bindings.steps must be a non-empty object keyed by the inserted step's short name")
	}
	inserted := map[string]bool{}
	for _, extension := range extensions {
		inserted[extension.Step] = true
	}
	for name, config := range steps {
		if !allowCallClosure && !inserted[name] {
			return nil, refusal("project_extension_invalid", "execution_bindings.steps."+name+" names a step no extension in this file inserts; a package's own program is bound in its workflow.yaml")
		}
		if _, ok := config.(map[string]any); !ok {
			return nil, refusal("project_extension_invalid", "execution_bindings.steps."+name+" must be an object")
		}
	}
	return steps, nil
}

func parseProjectExtensionRefs(values []string) (map[string]any, error) {
	refs := make(map[string]any, len(values))
	for _, value := range values {
		name, raw, ok := strings.Cut(value, "=")
		if !ok || name == "" || raw == "" || refs[name] != nil {
			return nil, refusal("project_extension_invalid_step_ref", "expected unique NAME=JSON")
		}
		var ref any
		if err := json.Unmarshal([]byte(raw), &ref); err != nil {
			return nil, refusal("project_extension_invalid_step_ref", err.Error())
		}
		data, _ := json.Marshal(ref)
		if err := flow.ValidateProtocol("ImmutableRef", data); err != nil {
			return nil, refusal("project_extension_invalid_step_ref", err.Error())
		}
		refs[name] = ref
	}
	return refs, nil
}

func parseProjectExtensionSources(values []string) (map[string]string, error) {
	sources := make(map[string]string, len(values))
	for _, value := range values {
		name, source, ok := strings.Cut(value, "=")
		if !ok || name == "" || source == "" || sources[name] != "" {
			return nil, refusal("project_extension_invalid_step_source", "expected unique NAME=FILE")
		}
		sources[name] = source
	}
	return sources, nil
}

func projectExtensionStepInputs(path, bound string) error {
	data, err := readFile(path, prifly.MaxDefinitionBytes)
	if err != nil {
		return err
	}
	format := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	value, err := flow.Parse(data, format)
	if err != nil {
		return refusal("project_extension_invalid_step_source", err.Error())
	}
	machine, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var step flow.StepDefinition
	if err := json.Unmarshal(machine, &step); err != nil {
		return refusal("project_extension_invalid_step_source", "step is not a StepDefinition")
	}
	return projectExtensionInputs(step, bound)
}

// Compilation already refuses a binding that names an undeclared port and a
// required input that no binding covers. `project extend` never compiles — it
// holds one step source, not the registry the whole graph resolves against —
// so the same two refusals are read here off that source instead. Declaring
// inputs is no longer the fault; leaving one required and unbindable is.
func projectExtensionInputs(step flow.StepDefinition, bound string) error {
	if bound != "" {
		if _, declared := step.Inputs[bound]; !declared {
			return refusal("project_extension_unknown_input", bound+" is not an input of the inserted step")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(step.Inputs)) {
		if name != bound && step.Inputs[name].Required {
			return refusal("project_extension_requires_full_yaml", "the inserted step requires input "+name+" and an extension binds at most one; a step that needs more belongs in a workflow graph you write yourself, not in extend.yaml")
		}
	}
	return nil
}

func projectExtensionWorkflowName(id string) string {
	return id[strings.LastIndex(id, "/")+1:]
}

func applyProjectExtension(workflow map[string]any, extension projectWorkflowExtension, ref any) error {
	stageID := extension.Step
	if extension.StageID != "" {
		stageID = extension.StageID
	}
	if extension.StageID == "" && (extension.Call != "" || extension.Composed) {
		stageID = extension.ID
	}
	definition, ok := workflow["definition"].(map[string]any)
	if !ok {
		return refusal("project_extension_invalid_workflow", "definition must be an object")
	}
	stages, ok := definition["stages"].(map[string]any)
	if !ok {
		return refusal("project_extension_invalid_workflow", "definition.stages must be an object")
	}
	if _, exists := stages[stageID]; exists {
		return refusal("project_extension_stage_conflict", stageID)
	}
	rawFrom, exists := stages[extension.From]
	if !exists {
		return refusal("project_extension_unknown_stage", extension.From)
	}
	if _, exists := stages[extension.To]; !exists {
		return refusal("project_extension_unknown_stage", extension.To)
	}
	from, ok := rawFrom.(map[string]any)
	if !ok {
		return refusal("project_extension_invalid_workflow", "source stage must be an object")
	}
	type route struct{ group, verdict string }
	routes := []route{}
	for _, group := range []string{"on", "on_complete"} {
		values, ok := from[group].(map[string]any)
		if !ok {
			continue
		}
		for verdict, target := range values {
			if target == extension.To {
				routes = append(routes, route{group, verdict})
			}
		}
	}
	for _, field := range []string{"on_limit", "on_error", "on_unknown", "default"} {
		if from[field] == extension.To {
			routes = append(routes, route{field, ""})
		}
	}
	if len(routes) == 0 {
		return refusal("project_extension_route_missing", extension.From+" → "+extension.To)
	}
	if len(routes) != 1 {
		return refusal("project_extension_route_ambiguous", extension.From+" → "+extension.To)
	}
	for _, target := range extension.On {
		if _, exists := stages[target]; !exists {
			return refusal("project_extension_unknown_stage", target)
		}
	}
	if extension.OnError != "" {
		if _, exists := stages[extension.OnError]; !exists {
			return refusal("project_extension_unknown_stage", extension.OnError)
		}
	}
	// Every other stage name an extension writes is checked against the graph
	// before anything moves; the producer it binds to is one of them.
	bindings := map[string]any{}
	for port, raw := range extension.Bindings {
		binding, err := flow.CompileAuthoringBinding(raw, nil)
		if err != nil {
			return refusal("project_extension_invalid", err.Error())
		}
		bindings[port] = binding
	}
	if extension.Input != "" {
		if _, exists := stages[extension.InputStage]; !exists {
			return refusal("project_extension_unknown_stage", extension.InputStage)
		}
		bindings[extension.Input] = map[string]any{"from": "stage_output", "stage_id": extension.InputStage, "port": extension.InputPort}
	}
	for port, expression := range extension.InputBindings {
		if extension.Composed && strings.HasPrefix(expression, "$inputs.") {
			bindings[port] = map[string]any{"from": "workflow_input", "port": strings.TrimPrefix(expression, "$inputs.")}
			continue
		}
		parts := strings.Split(strings.TrimPrefix(expression, projectExtensionStageSource), ".")
		if len(parts) != 2 {
			return refusal("project_extension_invalid", "input_bindings."+port+" requires $stages.STAGE.PORT")
		}
		if _, exists := stages[parts[0]]; !exists {
			return refusal("project_extension_unknown_stage", parts[0])
		}
		bindings[port] = map[string]any{"from": "stage_output", "stage_id": parts[0], "port": parts[1]}
	}
	selected := routes[0]
	if selected.verdict == "" {
		from[selected.group] = stageID
	} else {
		from[selected.group].(map[string]any)[selected.verdict] = stageID
	}
	// The routes go in as the same map type an authored stage carries: stored
	// as map[string]string, an inserted stage was invisible to the route search
	// above, so a second insertion aimed at an edge leaving the first was
	// refused with "route missing" for a route that was plainly there.
	on := make(map[string]any, len(extension.On))
	for verdict, target := range extension.On {
		on[verdict] = target
	}
	if extension.Call != "" {
		call := map[string]any{"kind": "call", "workflow_ref": ref, "input_bindings": bindings, "on": on}
		if extension.OnError != "" {
			call["on_error"] = extension.OnError
		}
		stages[stageID] = call
		return nil
	}
	stages[stageID] = map[string]any{"kind": "step", "step_ref": ref, "input_bindings": bindings, "on": on}
	if len(extension.ImpossibleVerdicts) != 0 {
		stages[stageID].(map[string]any)["impossible_verdicts"] = extension.ImpossibleVerdicts
		// Only v4 and later admit the declaration, so an insertion that carries
		// one raises the revision it is spliced into, exactly as authoring does.
		// Raises, never sets: assigning v4 here lowered a graph authored at a
		// later revision, and every route that revision added would then be
		// refused as unsupported -- a project's insertion silently rewriting
		// the package author's contract.
		// An insertion without a declaration leaves the sealed version untouched.
		current, _ := workflow["schema_version"].(string)
		// Absent means the compiler will derive it, so the insertion supplies
		// the lowest revision that admits the declaration. Present and known
		// and older is raised. Present and unknown is left alone: a revision
		// this build cannot place is one it must not rewrite.
		if current == "" || flow.WorkflowRevisionAtLeast(flow.WorkflowRevisionVerdictVersion, current) {
			workflow["schema_version"] = flow.WorkflowRevisionVerdictVersion
			current = flow.WorkflowRevisionVerdictVersion
		}
		// The set the resulting revision answers for is known right here, and
		// nowhere earlier: the extension is read before its target. Saying it
		// here turns a raw schema refusal about an enum into the two things an
		// author can act on -- the revision this graph is at, and the verdicts
		// it deals in.
		answered := flow.VerdictsRequiredBy(current)
		for _, verdict := range extension.ImpossibleVerdicts {
			if !slices.Contains(answered, verdict) {
				return refusal("project_extension_invalid", fmt.Sprintf("this workflow is at revision %s, which answers for %s; %q is not one of them, so an inserted stage cannot declare it impossible here", current, strings.Join(answered, ", "), verdict))
			}
		}
	}
	return nil
}

func readProjectProfile(root string) (projectProfile, error) {
	profilePath := filepath.Join(root, ".prifly", "project.yaml")
	data, err := os.ReadFile(profilePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return projectProfile{}, refusal("project_profile_missing", "initialize the repository with project init first")
		}
		return projectProfile{}, err
	}
	value, err := flow.Parse(data, "yaml")
	if err != nil {
		return projectProfile{}, refusal("project_profile_invalid", err.Error())
	}
	object, ok := value.(map[string]any)
	if !ok {
		return projectProfile{}, refusal("project_profile_invalid", "profile must be an object")
	}
	schema, _ := object["schema_version"].(string)
	if schema != "prifly-project-profile/2" && !projectNeutralProfile(schema) {
		return projectProfile{}, refusal("project_profile_invalid", "schema_version must be prifly-project-profile/2, /3, /4 or /5")
	}
	for key := range object {
		switch key {
		case "schema_version", "title", "hosts", "packages", "launches":
		case "worktree_naming":
			if schema != projectNamingProfileVersion && schema != projectOwnedNamingProfileVersion {
				return projectProfile{}, refusal("project_profile_invalid", "worktree_naming requires explicit prifly-project-profile/4")
			}
		default:
			return projectProfile{}, refusal("project_profile_invalid", "unknown field "+key)
		}
	}
	rawLaunches, exists := object["launches"]
	if !exists {
		return projectProfile{}, refusal("project_profile_invalid", "launches is required")
	}
	launches, ok := rawLaunches.(map[string]any)
	if !ok {
		return projectProfile{}, refusal("project_profile_invalid", "launches must be an object")
	}
	profile := projectProfile{SchemaVersion: schema, HostSkillsRoots: make(map[string]string, len(projectHosts)), Launches: make(map[string]projectLaunch, len(launches))}
	if raw, exists := object["title"]; exists {
		title, ok := raw.(string)
		if !ok || strings.TrimSpace(title) == "" {
			return projectProfile{}, refusal("project_profile_invalid", "title must be a non-empty string")
		}
		profile.Title = strings.TrimSpace(title)
	}
	if raw, present := object["worktree_naming"]; present {
		if schema != projectOwnedNamingProfileVersion {
			if object, ok := raw.(map[string]any); ok {
				if _, present := object["inputs"]; present {
					return projectProfile{}, refusal("project_profile_invalid", "naming inputs require prifly-project-profile/5")
				}
				if bindings, ok := object["bindings"].(map[string]any); ok {
					for _, rawBinding := range bindings {
						if binding, ok := rawBinding.(map[string]any); ok {
							if _, present := binding["naming_input"]; present {
								return projectProfile{}, refusal("project_profile_invalid", "naming_input requires prifly-project-profile/5")
							}
						}
					}
				}
			}
		}
		profile.WorktreeNaming, err = projectParseWorktreeNaming(raw)
		if err == nil && schema != projectOwnedNamingProfileVersion && profile.WorktreeNaming.owned() {
			return projectProfile{}, refusal("project_profile_invalid", "separate naming inputs require prifly-project-profile/5")
		}
		if err != nil {
			return projectProfile{}, err
		}
	}
	rawHosts, exists := object["hosts"]
	if !exists && schema == "prifly-project-profile/2" {
		return projectProfile{}, refusal("project_profile_invalid", "hosts is required by prifly-project-profile/2")
	}
	hosts := map[string]any{}
	if exists {
		hosts, ok = rawHosts.(map[string]any)
		if !ok {
			return projectProfile{}, refusal("project_profile_invalid", "hosts must be an object")
		}
	}
	if schema == "prifly-project-profile/2" && len(hosts) != len(projectHosts) {
		return projectProfile{}, refusal("project_profile_invalid", "hosts must declare every supported host")
	}
	for _, host := range projectHosts {
		if _, exists := hosts[host.ID]; !exists && projectNeutralProfile(schema) {
			continue
		}
		root, ok := hosts[host.ID].(string)
		if !ok || root != host.SkillsRoot {
			return projectProfile{}, refusal("project_profile_invalid", "host "+host.ID+" must use "+host.SkillsRoot)
		}
		profile.HostSkillsRoots[host.ID] = root
	}
	if len(profile.HostSkillsRoots) != len(hosts) {
		return projectProfile{}, refusal("project_profile_invalid", "hosts contains an unsupported host")
	}
	rawPackages, exists := object["packages"]
	if !exists {
		return projectProfile{}, refusal("project_profile_invalid", "packages is required by prifly-project-profile/2")
	}
	packages, ok := rawPackages.(map[string]any)
	if !ok {
		return projectProfile{}, refusal("project_profile_invalid", "packages must be an object")
	}
	profile.Packages = make(map[string]projectPackage, len(packages))
	for name, raw := range packages {
		if !projectLaunchID(name) {
			return projectProfile{}, refusal("project_profile_invalid", "package name must contain lowercase letters, digits, - or _")
		}
		entry, ok := raw.(map[string]any)
		if !ok {
			return projectProfile{}, refusal("project_profile_invalid", "package "+name+" must be an object")
		}
		for key := range entry {
			switch key {
			case "source", "origin":
			default:
				return projectProfile{}, refusal("project_profile_invalid", "package "+name+" has unknown field "+key)
			}
		}
		source, ok := entry["source"].(string)
		if !ok || source == "" {
			return projectProfile{}, refusal("project_profile_invalid", "package "+name+" source must be a non-empty string")
		}
		if _, err := projectPackageSourceLocation(root, source); err != nil {
			return projectProfile{}, err
		}
		pkg := projectPackage{Source: source}
		if raw, exists := entry["origin"]; exists {
			origin, err := parseProjectWorkflowOrigin(name, raw)
			if err != nil {
				return projectProfile{}, err
			}
			pkg.Origin = &origin
		}
		profile.Packages[name] = pkg
	}
	for id, raw := range launches {
		if !projectLaunchID(id) {
			return projectProfile{}, refusal("project_profile_invalid", "launch ID must contain lowercase letters, digits, - or _")
		}
		object, ok := raw.(map[string]any)
		if !ok {
			return projectProfile{}, refusal("project_profile_invalid", "launch "+id+" must be an object")
		}
		for key := range object {
			switch key {
			case "title", "description", "kind", "workflow", "workspace", "preflight":
			default:
				return projectProfile{}, refusal("project_profile_invalid", "unknown field in launch "+id+": "+key)
			}
		}
		launch := projectLaunch{}
		for _, field := range []struct {
			name   string
			target *string
		}{
			{"title", &launch.Title}, {"description", &launch.Description}, {"kind", &launch.Kind}, {"workflow", &launch.Workflow}, {"workspace", &launch.Workspace},
		} {
			if value, exists := object[field.name]; exists {
				text, ok := value.(string)
				if !ok {
					return projectProfile{}, refusal("project_profile_invalid", "launch "+id+" field "+field.name+" must be a string")
				}
				*field.target = text
			}
		}
		if launch.Title == "" || launch.Description == "" {
			return projectProfile{}, refusal("project_profile_invalid", "launch "+id+" requires title and description")
		}
		if launch.Kind != "workflow" || launch.Workflow == "" {
			return projectProfile{}, refusal("project_profile_invalid", "launch "+id+" kind must be workflow with workflow source")
		}
		if launch.Workspace != "" && launch.Workspace != "worktree" && launch.Workspace != "checkout" {
			return projectProfile{}, refusal("project_profile_invalid", "launch "+id+" workspace must be worktree or checkout")
		}
		if raw, exists := object["preflight"]; exists {
			preflight, err := readProjectLaunchPreflight(id, raw)
			if err != nil {
				return projectProfile{}, err
			}
			launch.Preflight = preflight
		}
		profile.Launches[id] = launch
	}
	return profile, nil
}

func (profile projectProfile) skillsRoot(hostID string) (string, error) {
	root, ok := profile.HostSkillsRoots[hostID]
	if !ok {
		return "", refusal("project_compile_unknown_host", hostID)
	}
	return root, nil
}

func (profile projectProfile) hosts() []projectHost {
	hosts := make([]projectHost, 0, len(profile.HostSkillsRoots))
	for _, host := range projectHosts {
		if _, exists := profile.HostSkillsRoots[host.ID]; exists {
			hosts = append(hosts, host)
		}
	}
	return hosts
}

func projectSelectedHosts(ids []string) ([]projectHost, error) {
	selected := make(map[string]bool, len(ids))
	for _, id := range ids {
		if selected[id] {
			return nil, refusal("project_runner_invalid_host", "duplicate host "+id)
		}
		selected[id] = true
	}
	hosts := make([]projectHost, 0, len(ids))
	for _, host := range projectHosts {
		if selected[host.ID] {
			hosts = append(hosts, host)
		}
	}
	if len(hosts) != len(ids) {
		return nil, refusal("project_runner_invalid_host", "supported hosts are codex-cli, codex-app and claude-code")
	}
	return hosts, nil
}

func (profile projectProfile) launchDetails(root string) ([]projectLaunchDetail, error) {
	ids := make([]string, 0, len(profile.Launches))
	for id := range profile.Launches {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	result := make([]projectLaunchDetail, 0, len(ids))
	for _, id := range ids {
		launch := profile.Launches[id]
		detail := projectLaunchDetail{ID: id, Title: launch.Title, Description: launch.Description, Kind: launch.Kind}
		path, err := projectLaunchSource(root, launch.Workflow)
		if err != nil {
			return nil, err
		}
		if filepath.Base(path) != "workflow.yaml" {
			return nil, refusal("project_profile_invalid", "workflow "+id+" must name a workflow folder root")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		value, err := flow.Parse(data, "yaml")
		if err != nil {
			return nil, refusal("project_profile_invalid", "workflow "+id+": "+err.Error())
		}
		object, ok := value.(map[string]any)
		if !ok || object["authoring"] != projectWorkflowFolderVersion && object["authoring"] != projectWorkflowCompositionVersion && object["authoring"] != projectUnifiedFolderVersion {
			return nil, refusal("project_profile_invalid", "workflow "+id+" must be a prifly-project-workflow/1 folder root or an opt-in prifly-project-workflow/2 folder root")
		}
		if object["authoring"] == projectWorkflowCompositionVersion || object["authoring"] == projectUnifiedFolderVersion {
			source, err := readProjectWorkflowFolder(root, filepath.Dir(path))
			if err != nil {
				return nil, err
			}
			value = source.RootValue
		}
		inputs, err := projectFolderLaunchInputs(value)
		if err != nil {
			return nil, refusal("project_profile_invalid", "workflow "+id+": "+err.Error())
		}
		detail.Source, detail.Inputs = launch.Workflow, inputs
		result = append(result, detail)
	}
	return result, nil
}

func projectFolderLaunchInputs(value any) ([]projectLaunchInput, error) {
	workflow, err := projectFolderWorkflowDefinition(value)
	if err != nil {
		return nil, err
	}
	raw, exists := workflow["inputs"]
	if !exists {
		return nil, errors.New("workflow.yaml requires inputs")
	}
	inputs, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("workflow.yaml inputs must be an object")
	}
	names := make([]string, 0, len(inputs))
	for name := range inputs {
		names = append(names, name)
	}
	sort.Strings(names)
	result := make([]projectLaunchInput, 0, len(names))
	for _, name := range names {
		input := projectLaunchInput{Name: name, Required: true, Format: "json"}
		if details, ok := inputs[name].(map[string]any); ok {
			_, input.Configured = details["configuration"]
			if required, exists := details["required"]; exists {
				value, ok := required.(bool)
				if !ok {
					return nil, errors.New("workflow.yaml input required must be boolean")
				}
				input.Required = value
			}
			if format, exists := details["format"]; exists {
				value, ok := format.(string)
				if !ok || value == "" {
					return nil, errors.New("workflow.yaml input format must be a non-empty string")
				}
				input.Format = value
			}
		}
		result = append(result, input)
	}
	return result, nil
}

func projectLaunchSource(root, source string) (string, error) {
	if source == "" || filepath.IsAbs(source) {
		return "", refusal("project_profile_invalid", "launch source must be a relative .prifly path")
	}
	profileRoot, err := canonicalProjectPath(filepath.Join(root, ".prifly"))
	if err != nil {
		return "", err
	}
	path, err := canonicalProjectPath(filepath.Join(root, source))
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(profileRoot, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", refusal("project_profile_invalid", "launch source must stay inside .prifly")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", refusal("project_profile_invalid", "launch source does not exist: "+source)
	}
	if !info.Mode().IsRegular() {
		return "", refusal("project_profile_invalid", "launch source must be a regular file: "+source)
	}
	return path, nil
}

func projectPackageSourceLocation(root, source string) (string, error) {
	if source == "" || filepath.IsAbs(source) {
		return "", refusal("project_profile_invalid", "package source must be a relative .prifly path")
	}
	profileRoot, err := canonicalProjectPath(filepath.Join(root, ".prifly"))
	if err != nil {
		return "", err
	}
	path, err := canonicalProjectPath(filepath.Join(root, source))
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(profileRoot, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", refusal("project_profile_invalid", "package source must stay inside .prifly")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", refusal("project_profile_invalid", "package source does not exist: "+source)
	}
	if !info.IsDir() {
		return "", refusal("project_profile_invalid", "package source must be a workflow folder: "+source)
	}
	return path, nil
}

func projectLaunchID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, character := range id {
		if !(character >= 'a' && character <= 'z' || character >= '0' && character <= '9' || character == '-' || character == '_') {
			return false
		}
	}
	return true
}

// Project discovery does not require Git. Only the published /2 contract
// retains its Git-root requirement; a fresh folder will become /3 at init.
func projectRoot(ctx context.Context, path string) (string, error) {
	directory, err := canonicalProjectPath(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(directory)
	if err != nil || !info.IsDir() {
		return "", refusal("project_root_invalid", "project path must be an existing directory")
	}
	for parent := directory; ; parent = filepath.Dir(parent) {
		info, err := os.Lstat(filepath.Join(parent, ".prifly"))
		if err == nil {
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return "", refusal("project_profile_invalid", ".prifly must be a real directory")
			}
			if _, err := os.Lstat(filepath.Join(parent, ".prifly", "project.yaml")); errors.Is(err, os.ErrNotExist) {
				// A bare .prifly is a profile only where the command started: an
				// ancestor's is somebody else's directory, and the one under HOME
				// is the engine's own user directory, above every repository.
				if parent == directory {
					return parent, nil
				}
			} else if err != nil {
				return "", err
			} else {
				return projectRootProfile(ctx, parent)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if filepath.Dir(parent) == parent {
			return directory, nil
		}
	}
}

// projectRootProfile is the discovered profile at root, after its own checks.
func projectRootProfile(ctx context.Context, root string) (string, error) {
	profile, err := readProjectProfile(root)
	if err != nil {
		return "", err
	}
	if profile.SchemaVersion == "prifly-project-profile/2" {
		gitRoot, err := projectRepositoryRoot(ctx, root)
		if err != nil {
			return "", err
		}
		if gitRoot != root {
			return "", refusal("repository_required", "profile /2 must be at the Git repository root")
		}
	}
	return root, nil
}

func projectRepositoryRoot(ctx context.Context, path string) (string, error) {
	directory, err := canonicalProjectPath(path)
	if err != nil {
		return "", err
	}
	command := exec.CommandContext(ctx, "git", "-C", directory, "rev-parse", "--show-toplevel")
	output, err := command.Output()
	if err != nil {
		return "", refusal("repository_required", "project init requires an existing Git repository")
	}
	return canonicalProjectPath(strings.TrimSpace(string(output)))
}

func canonicalProjectPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	absolute = filepath.Clean(absolute)
	for parent := absolute; ; parent = filepath.Dir(parent) {
		resolved, err := filepath.EvalSymlinks(parent)
		if err == nil {
			relative, err := filepath.Rel(parent, absolute)
			if err != nil {
				return "", err
			}
			return filepath.Join(resolved, relative), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		next := filepath.Dir(parent)
		if next == parent {
			return "", err
		}
	}
}

func projectPathsOverlap(first, second string) bool {
	inside := func(parent, child string) bool {
		relative, err := filepath.Rel(parent, child)
		return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
	}
	return inside(first, second) || inside(second, first)
}

func defaultProjectAuthorityRoot(repository string) (string, error) {
	base, err := priflyUserDir()
	if err != nil {
		return "", &prifly.Fault{Code: "local_state_root_unavailable", Cause: err}
	}
	digest := sha256.Sum256([]byte(repository))
	return filepath.Join(base, "authorities", hex.EncodeToString(digest[:])), nil
}

func projectExecutable() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", &prifly.Fault{Code: "prifly_executable_unavailable", Cause: err}
	}
	return canonicalProjectPath(path)
}

func ensureProjectAuthority(root string) error {
	engine, err := prifly.Open(root, true)
	if err == nil {
		defer engine.Close()
		return checkProjectAuthority(engine)
	}
	if err := prifly.InitProjectProfile(root); err != nil {
		return err
	}
	// A project authority starts able to run two attempts at once: with one,
	// a second Run of the project queued behind the first until someone ran
	// capacity set. Authorities made before keep what they have.
	engine, err = prifly.Open(root, false)
	if err != nil {
		return err
	}
	defer engine.Close()
	_, err = engine.SetAdmissionCapacity(context.Background(), prifly.CapacityRequest{CommandID: "command:project-authority-capacity", Capacity: projectAuthorityCapacity, Reason: "a new project authority runs two Runs side by side"})
	return err
}

// projectAuthorityCapacity is the admission capacity a new project authority
// starts with.
const projectAuthorityCapacity = 2

// checkProjectAuthority refuses an authority that cannot run project launches.
// Both refusals carry their own code rather than the generic usage one: a cold
// start met them with the code in the message and "help" in the actions, tried
// prifly init with a profile flag, and spent the detour finding that the only
// authority a launch accepts is one project init made.
func checkProjectAuthority(engine *prifly.Engine) error {
	if engine.Config.Configuration.SemanticsProfile != flow.CoreProfile {
		return &prifly.Fault{Code: "authority_profile_incompatible", Message: "project workflows require a core-workflow/1 authority; create one with project init --repository DIR --state-root DIR, which is the only command that writes an authority a launch accepts"}
	}
	if engine.Config.Configuration.SchemaVersion != prifly.CoreContextConfigVersion {
		return &prifly.Fault{Code: "authority_configuration_incompatible", Message: "this authority was written by another Pri-Fly version or by another command; create one with project init --repository DIR --state-root DIR, and point .prifly/local.yaml at it"}
	}
	return nil
}

func projectLocalSource(authority, executable string) string {
	return "# This file tells the local CLI where its machine-only authority lives.\n" +
		"# It is ignored by Git because its paths are user-specific.\n" +
		"authority_root: " + strconv.Quote(authority) + "\n" +
		"prifly_executable: " + strconv.Quote(executable) + "\n"
}

func projectRunnerPath(root string, host projectHost) string {
	return filepath.Join(root, filepath.FromSlash(host.SkillsRoot), "prifly-run")
}

const projectRunnerLaunchChoiceInstructions = ` lists the current declared launches with exact ID, title,
description and inputs. An exact valid ID supplied by the developer needs no
second choice or advice. Never substitute a similar ID for an unknown one.
If no launches exist, explain that and stop; do not install one automatically.

For a finite launch choice and the declared finite questionnaire answers, call
{{launch_question_tools}} when provided and applicable under its current tool
contract and mode. Do not switch host modes to obtain a tool. Use real options
with exact ID mappings and short descriptions, not Markdown buttons. Without an
applicable tool, ask one explicit text question and wait for the answer.
A tool receipt, preselected option, dismissal or timeout is not a user answer.
For an asynchronous question, wait for the separate actual user reply before
choosing an ID or reading that launch's questionnaire; independent read-only
work may continue. Before the answer, do not import a package, acquire a claim,
create a Run or call project start. A supplied answer must match the current
list; free text does not authorize a guessed ID. If the set exceeds the tool's
limit, use deterministic pages with next/back and a way to defer or decline;
every ID must remain reachable. For a single launch, skip advice and ask for
explicit selection (a real defer option can satisfy a tool's option minimum).
Free text, file paths and arbitrary JSON stay free-form, never fake choices.
A preference tool does not authorize executable effects when its contract
forbids approvals; use the separate permitted confirmation channel below.

Advice is optional and separate from selection. Only when the developer is
choosing among multiple launches by a described task, the project allows it
and the developer has not skipped advice, consider a recommendation. Use the
listed title/description and PROJECT.md criteria, not words in IDs, package
names, nearby files or a remote catalog. PROJECT.md may disable advice entirely
or exclude individual launches from recommendations; all declared launches
remain selectable, including excluded ones. When purposes justify advice,
name one exact ID and one short reason, marking it as recommended in the
choice. Do not claim input, environment or admission compatibility before
prepare. If purposes are insufficient, say so briefly and leave manual choice
available. Without task text, offer optional task description for advice or
direct selection; never require a task solely to choose. With advice skipped
or disabled, show the same native choice without inventing a recommendation.
The developer's explicit alternative wins without another recommendation.
Selection and advice do not confirm the prepared execution summary.

`

const projectRunnerTaskTransferInstructions = `Preserve the original task text and URLs independently of the advice. After
selection, bind them only to the chosen workflow's declared input and format:
use the supplied file/ref, or package the original text according to that
schema. Do not replace the task with the recommendation's reason, invent a
universal task port or require a RunBrief. If the mapping is unclear, ask;
collect other missing values normally. A file-only workflow receives only its
declared files, without a fabricated task.

`

// projectRunnerSkill adds current guidance without altering released templates.
const projectRunnerQueueInstructions = `
## Optional local task queue

Only when the developer asks for queue intake, use project queue list/show.
To take the next task, choose a unique owner session identity and call
project queue claim-next --repository REPOSITORY --owner OWNER --command-id ID.
This records ownership only. It chooses no launch and starts no program or Run.
Read project queue show --task-id TASK_ID; preserve the exact request_bytes
(base64 UTF-8 TaskInput), revision, request digest, owner and claim generation.
Keep raw_text separately from the chosen workflow's declared typed input.

Show project workflows and wait for the actual launch choice, using this host's
native question tool under its current contract. Never infer the launch or
required typed JSON from the task title, priority or prose. A question-tool
receipt or preselection is not an answer. While a choice or required answer is
missing, keep the claim and stop execution; do not drain another task.

Carry --task-id ID --task-owner OWNER --task-revision N
--task-claim-generation G through questionnaire, questionnaire --prepare and
project start/continue/recover. Queue prepare returns project-launch-summary/4;
review its queue_task and typed input digests and use its exact
--expected-launch-digest plus a stable --command-id for start. The original
request is independent of those typed inputs; do not discard it. After start,
run status exposes sealed queue_request_bytes and queue_task: use that Run's
request revision even if the queue task is edited later. Source-bound
continuation keeps the same Task ID with the current reviewed selection.

Before retrying, read show and its intents/associations. A recorded result or
Run is the existing launch. queue_reconcile_required means inspect that intent
with project queue reconcile, never repeat preflight or create another Run.
A dispatching intent without a Run may still have external or child effects;
only the owner can establish effects_resolved with a reason after dispatcher
termination. No timeout makes a claim ready. Release/complete are explicit
owner decisions with the same selection and a stable command identity;
complete means local processing done, never tracker acceptance or publication.
Never automatically launch or claim the next task when this Run finishes.

`

const projectRunnerCallExtensionInstructions = "\nNative calls, including project call extensions, enter a child WorkflowInvocation\n" +
	"inside this same Run and claim. Follow run next and take only the descendant\n" +
	"leaf session task; the caller stage is not a worker. Never launch nested\n" +
	"project start or invent child outputs. Partial/rejected outcomes follow the\n" +
	"authored routes; cancellation may leave the caller waiting/blocked_child until\n" +
	"native settlement. It does not prove an external actor stopped. A changed\n" +
	"accepted child requires a reviewed legal root replay point, not stale output reuse.\n"

func projectRunnerSkillBeforeHandbook(host projectHost) string {
	return strings.Replace(projectRunnerSkillBeforeWorktreeNaming(host), "## 1. Start\n", "## 1. Start\n"+projectRunnerWorktreeNamingInstructions, 1)
}

const projectRunnerWorktreeNamingInstructions = "\nProject profile /4 may declare worktree_naming with explicit constant or JSON input bindings.\n" +
	"Collect only the declared launch inputs; never infer naming data from task prose or queue metadata.\n" +
	"A project-launch-summary/5 may also carry queue_task. Show worktree_naming and\n" +
	"worktree_name_preview: reserved=false means the candidate is not reserved. Review the\n" +
	"first-free policy; start may choose its next free suffix. A changed policy or input\n" +
	"needs a new review digest. For a handover show the recorded worktree_claim instead.\n" +
	"Use the actual workspace_path and repository_workspace returned by the authority;\n" +
	"never move or rename its directory or branch. Reuse a stable command ID for a retry.\n\n"

// Preserve the exact runner distributed before worktree naming.
func projectRunnerSkillBeforeWorktreeNaming(host projectHost) string {
	return strings.Replace(projectRunnerSkillBeforeCallExtensions(host), "## 2. Drive\n", "## 2. Drive\n"+projectRunnerCallExtensionInstructions, 1)
}

func projectRunnerSkillBeforeCallExtensions(host projectHost) string {
	return strings.Replace(projectRunnerSkillBeforeQueue(host), "## 1. Start\n", projectRunnerQueueInstructions+"## 1. Start\n", 1)
}

func projectRunnerSkillBeforeQueue(host projectHost) string {
	tools := "`request_user_input`, otherwise `request_user_input_async`"
	if host.ID == "claude-code" {
		tools = "`AskUserQuestion`"
	}
	choice := strings.ReplaceAll(projectRunnerLaunchChoiceInstructions, "{{launch_question_tools}}", tools)
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.NewReplacer(
		" lists launches. If the\ndeveloper named no exact launch ID, show the list and wait; do not infer one\nfrom task wording or nearby files.\n\n", choice,
		"Collect typed inputs with", projectRunnerTaskTransferInstructions+"Collect typed inputs with",
		"("+questionTool+") rather than Markdown buttons", "("+tools+") under its current contract and mode rather than Markdown buttons",
		"is unavailable, ask one explicit text question and wait without mutation.", "is unavailable or inapplicable, ask one explicit text question and wait without mutation.\nFor an asynchronous tool, wait for the actual user reply; its receipt and\npreselection are not answers. Do not switch host modes for a question.",
	).Replace(projectRunnerSkillBeforeLaunchAdvice(host))
}

// Preserve the exact runner distributed before optional launch advice.
func projectRunnerSkillBeforeLaunchAdvice(host projectHost) string {
	return strings.NewReplacer(
		"continuation. Call `project continue --prepare --launch ID --source-run RUN_ID`", "continuation. Call `project continue --prepare --repository REPOSITORY --launch ID --source-run RUN_ID`",
		"Run; `resume_prefix_empty` means nothing would be carried: start anew.", "Run. Repeated resumes carry inherited and local accepted stages together.\nChoose the current source Run, whose claim is transferred; never reset its tree.\n`--from-stage` may name an inherited accepted root stage, never a nested stage.\n`resume_prefix_empty` means the reviewed prefix is truly empty: preserve dirty work\nbefore reviewing a new start. Missing ancestry is `recover_evidence_unavailable`.",
		"for the move a Run has; both are answers, not suggestions. Two", "for its current action. The continuations list indexes declarations; it is not admission.\nConcrete prepare checks evidence, compatibility and the source claim. Two",
	).Replace(projectRunnerSkillBeforeChainedResume(host))
}

// Keep the previous release byte-identical so runners update recognizes it.
func projectRunnerSkillBeforeChainedResume(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.ReplaceAll(strings.ReplaceAll(projectRunnerSkillTemplate, "{{host}}", host.ID), "{{question_tool}}", questionTool)
}

func projectRunnerSkillBeforeControlLoop(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.ReplaceAll(strings.ReplaceAll(projectRunnerSkillTemplateCurrent, "{{host}}", host.ID), "{{question_tool}}", questionTool)
}

func projectRunnerSkillBeforeContinuation(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.ReplaceAll(strings.ReplaceAll(projectRunnerSkillTemplateBeforeContinuation, "{{host}}", host.ID), "{{question_tool}}", questionTool)
}

func projectRunnerSkillBeforeHandoff(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.ReplaceAll(strings.ReplaceAll(projectRunnerSkillTemplateBeforeHandoff, "{{host}}", host.ID), "{{question_tool}}", questionTool)
}

func projectRunnerSkillBeforeAwaitingHost(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.ReplaceAll(strings.ReplaceAll(projectRunnerSkillTemplateBeforeAwaitingHost, "{{host}}", host.ID), "{{question_tool}}", questionTool)
}

func projectRunnerSkillBeforeQuestions(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.ReplaceAll(strings.ReplaceAll(projectRunnerSkillTemplateBeforeQuestions, "{{host}}", host.ID), "{{question_tool}}", questionTool)
}

func projectRunnerSkillBeforeDecisionKeys(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.ReplaceAll(strings.ReplaceAll(projectRunnerSkillTemplateBeforeDecisionKeys, "{{host}}", host.ID), "{{question_tool}}", questionTool)
}

func projectRunnerSkillBeforeResources(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.ReplaceAll(strings.ReplaceAll(projectRunnerSkillTemplateBeforeResources, "{{host}}", host.ID), "{{question_tool}}", questionTool)
}

func projectRunnerSkillBeforeResume(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.ReplaceAll(strings.ReplaceAll(projectRunnerSkillTemplateBeforeResume, "{{host}}", host.ID), "{{question_tool}}", questionTool)
}

func projectRunnerSkillBeforeDeclaredContinuation(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.ReplaceAll(strings.ReplaceAll(projectRunnerSkillTemplateBeforeDeclaredContinuation, "{{host}}", host.ID), "{{question_tool}}", questionTool)
}

func projectRunnerSkillBeforeExplicitHead(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.ReplaceAll(strings.ReplaceAll(projectRunnerSkillTemplateBeforeExplicitHead, "{{host}}", host.ID), "{{question_tool}}", questionTool)
}

// projectRunnerSkillBeforeModelProfile is the runner as it stood before a task
// could name the model profile its step declared.
func projectRunnerSkillBeforeTranslation(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.ReplaceAll(strings.ReplaceAll(projectRunnerSkillTemplateBeforeTranslation, "{{host}}", host.ID), "{{question_tool}}", questionTool)
}

func projectRunnerSkillBeforeModelProfile(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	return strings.ReplaceAll(strings.ReplaceAll(projectRunnerSkillTemplateBeforeModelProfile, "{{host}}", host.ID), "{{question_tool}}", questionTool)
}

func projectRunnerSkillBeforeShortening(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	questions := strings.ReplaceAll(projectNeutralQuestionInstructions, "{{question_tool}}", questionTool)
	return projectRunnerSkillFromTemplate(host, projectRunnerSkillTemplateBeforeShortening, questions) + projectTimedDecisionBridgeInstructions + projectNeutralCatalogInstructions
}

func projectRunnerSkillBeforeEffectsRule(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	questions := strings.ReplaceAll(projectNeutralQuestionInstructions, "{{question_tool}}", questionTool)
	return projectRunnerSkillFromTemplate(host, projectRunnerSkillTemplateBeforeEffectsRule, questions) + projectTimedDecisionBridgeInstructions + projectNeutralCatalogInstructions
}

func projectRunnerSkillBeforeAttemptField(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	questions := strings.ReplaceAll(projectNeutralQuestionInstructions, "{{question_tool}}", questionTool)
	return projectRunnerSkillFromTemplate(host, projectRunnerSkillTemplateBeforeAttemptField, questions) + projectTimedDecisionBridgeInstructions + projectNeutralCatalogInstructions
}

func projectRunnerSkillBeforeWorkspace(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	questions := strings.ReplaceAll(projectNeutralQuestionInstructions, "{{question_tool}}", questionTool)
	return projectRunnerSkillFromTemplate(host, projectRunnerSkillTemplateBeforeWorkspace, questions) + projectTimedDecisionBridgeInstructions + projectNeutralCatalogInstructions
}

func projectRunnerSkillBeforeOverlay(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	questions := strings.ReplaceAll(projectNeutralQuestionInstructions, "{{question_tool}}", questionTool)
	return projectRunnerSkillFromTemplate(host, projectRunnerSkillTemplateBeforeOverlay, questions) + projectTimedDecisionBridgeInstructions + projectNeutralCatalogInstructions
}

func projectRunnerSkillBeforeEffects(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	questions := strings.ReplaceAll(projectNeutralQuestionInstructions, "{{question_tool}}", questionTool)
	return projectRunnerSkillFromTemplate(host, projectRunnerSkillTemplateBeforeEffects, questions) + projectTimedDecisionBridgeInstructions + projectNeutralCatalogInstructions
}

func projectRunnerSkillBeforeAttemptID(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	questions := strings.ReplaceAll(projectNeutralQuestionInstructions, "{{question_tool}}", questionTool)
	return projectRunnerSkillFromTemplate(host, projectRunnerSkillTemplateBeforeAttemptID, questions) + projectTimedDecisionBridgeInstructions + projectNeutralCatalogInstructions
}

func projectRunnerSkillBeforeStateID(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	questions := strings.ReplaceAll(projectNeutralQuestionInstructions, "{{question_tool}}", questionTool)
	return projectRunnerSkillFromTemplate(host, projectRunnerSkillTemplateBeforeStateID, questions) + projectTimedDecisionBridgeInstructions + projectNeutralCatalogInstructions
}

func projectRunnerSkillBeforeTiming(host projectHost) string {
	questionTool := "request_user_input"
	if host.ID == "claude-code" {
		questionTool = "AskUserQuestion"
	}
	questions := strings.ReplaceAll(projectNeutralQuestionInstructions, "{{question_tool}}", questionTool)
	return projectRunnerSkillFromTemplate(host, projectRunnerSkillTemplateBeforeTiming, questions) + projectDecisionBridgeInstructions + projectNeutralCatalogInstructions
}

func projectRunnerSkillBeforeNeutral(host projectHost) string {
	return projectRunnerSkillBeforeCatalog(host) + projectCatalogInstructions
}

func projectRunnerSkillBeforeCatalog(host projectHost) string {
	return projectRunnerSkillBeforeDecisionBridge(host) + projectDecisionBridgeInstructions
}

func projectRunnerSkillBeforeDecisionBridge(host projectHost) string {
	return projectRunnerSkillFromTemplate(host, projectRunnerSkillTemplateBeforeNeutral, projectRunnerQuestions(host))
}

func projectRunnerSkillBeforeRequestDigest(host projectHost) string {
	return projectRunnerSkillFromTemplate(host, projectRunnerSkillTemplateBeforeRequestDigest, projectRunnerQuestions(host)) + projectDecisionBridgeInstructions + projectCatalogInstructions
}

func projectPreviousRunnerSkill(host projectHost) string {
	questions := projectPreviousCodexQuestionInstructions
	if host.ID == "claude-code" {
		questions = projectPreviousClaudeQuestionInstructions
	}
	return projectRunnerSkillFromTemplate(host, projectPreviousRunnerSkillTemplate, questions)
}

func projectRunnerQuestions(host projectHost) string {
	questions := projectCodexQuestionInstructions
	if host.ID == "claude-code" {
		questions = projectClaudeQuestionInstructions
	}
	return questions
}

func projectRunnerSkillFromTemplate(host projectHost, template, questions string) string {
	return strings.ReplaceAll(template, "{{host}}", host.ID) + questions
}

func projectRunnerSkillAccepted(host projectHost, skill string) bool {
	for _, known := range projectKnownRunnerSkills(host) {
		if skill == known {
			return true
		}
	}
	return skill == projectRunnerSkill(host)
}

// projectKnownRunnerSkills lists every runner an earlier release installed, in
// no particular order. A file matching one of them is generated, not authored,
// so it may be replaced.
func projectKnownRunnerSkills(host projectHost) []string {
	return []string{projectRunnerSkillBeforeNeutral(host), projectRunnerSkillBeforeRequestDigest(host), projectRunnerSkillBeforeCatalog(host), projectRunnerSkillBeforeDecisionBridge(host), projectPreviousRunnerSkill(host), projectRunnerSkillBeforeTiming(host), projectRunnerSkillBeforeStateID(host), projectRunnerSkillBeforeAttemptID(host), projectRunnerSkillBeforeEffects(host), projectRunnerSkillBeforeOverlay(host), projectRunnerSkillBeforeWorkspace(host), projectRunnerSkillBeforeAttemptField(host), projectRunnerSkillBeforeEffectsRule(host), projectRunnerSkillBeforeShortening(host), projectRunnerSkillBeforeModelProfile(host), projectRunnerSkillBeforeTranslation(host), projectRunnerSkillBeforeControlLoop(host), projectRunnerSkillBeforeContinuation(host), projectRunnerSkillBeforeExplicitHead(host), projectRunnerSkillBeforeDeclaredContinuation(host), projectRunnerSkillBeforeHandoff(host), projectRunnerSkillBeforeResume(host), projectRunnerSkillBeforeAwaitingHost(host), projectRunnerSkillBeforeQuestions(host), projectRunnerSkillBeforeDecisionKeys(host), projectRunnerSkillBeforeResources(host), projectRunnerSkillBeforeChainedResume(host), projectRunnerSkillBeforeLaunchAdvice(host), projectRunnerSkillBeforeQueue(host), projectRunnerSkillBeforeCallExtensions(host), projectRunnerSkillBeforeWorktreeNaming(host), projectRunnerSkillBeforeHandbook(host), projectRunnerSkillBeforeOwnerAttempts(host), projectRunnerSkillBeforeAttachments(host), projectRunnerSkillBeforeNamedTake(host), projectRunnerSkillBeforeEpicRouting(host)}
}

func checkProjectRunnerRoot(root string, host projectHost) error {
	path := root
	for _, part := range strings.Split(host.SkillsRoot, "/") {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return refusal("project_runner_conflict", "host skills roots must use real directories inside the project")
		}
	}
	return nil
}

func checkProjectRunners(root string, hosts ...projectHost) error {
	for _, host := range hosts {
		if err := checkProjectRunnerRoot(root, host); err != nil {
			return err
		}
		path := projectRunnerPath(root, host)
		if _, err := os.Lstat(path); err == nil {
			return projectRunnerConflict(host)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// existingProjectProfile accepts the tracked half of a freshly cloned project
// without treating it as an instruction to replace the team's workflow rules.
func existingProjectProfile(root, profile string) (bool, []string, error) {
	info, err := os.Lstat(profile)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, nil, refusal("project_profile_invalid", ".prifly must be a real directory")
	}
	if _, err := os.Lstat(filepath.Join(profile, "project.yaml")); errors.Is(err, os.ErrNotExist) {
		// Reporting "run project init first" to project init said nothing about
		// what it found. A half-removed profile is a repository state, and the
		// two ways out of it are the two the owner has.
		return false, nil, refusal("project_profile_incomplete", ".prifly exists without project.yaml; restore it from version control, or remove .prifly to initialize the repository again")
	} else if err != nil {
		return false, nil, err
	}
	parsed, err := readProjectProfile(root)
	if err != nil {
		return false, nil, err
	}
	missing, err := checkExistingProjectRunners(root, parsed.hosts()...)
	if err != nil {
		return false, nil, err
	}

	ignored, err := os.ReadFile(filepath.Join(profile, ".gitignore"))
	if err != nil || !strings.Contains("\n"+strings.TrimSpace(string(ignored))+"\n", "\nlocal.yaml\n") {
		return false, nil, refusal("project_local_ignore_missing", ".prifly/.gitignore must ignore local.yaml")
	}
	return true, missing, nil
}

// checkExistingProjectRunners reads the runners a shared profile declares and
// reports the ones this clone does not hold. Absence is not a refusal: the
// profile is shared and the runners are not, so a machine that keeps only its
// own host is the ordinary case, and demanding a foreign runner deadlocked the
// one command able to write it. A runner that is present but not one this
// build knows is still a conflict: replacing it is somebody's local work.
func checkExistingProjectRunners(root string, hosts ...projectHost) (missing []string, err error) {
	missing = []string{}
	for _, host := range hosts {
		if err := checkProjectRunnerRoot(root, host); err != nil {
			return nil, err
		}
		path := filepath.Join(projectRunnerPath(root, host), "SKILL.md")
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			missing = append(missing, host.ID)
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return nil, projectRunnerConflict(host)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if !projectRunnerSkillAccepted(host, string(data)) {
			return nil, projectRunnerConflict(host)
		}
	}
	return missing, nil
}

// projectRunnerConflict names the file and the way out. "was not overwritten"
// alone, with the generic help behind it, sent a cold start looking for a
// command that does not exist; the refusal code itself now carries the two
// commands that resolve it.
func projectRunnerConflict(host projectHost) error {
	path := filepath.ToSlash(filepath.Join(host.SkillsRoot, "prifly-run"))
	return &prifly.Fault{Code: "project_runner_conflict", Message: "existing " + path + " was not overwritten; move the local edit into " + path + "/PROJECT.md and let project runners update replace SKILL.md, or remove the file and let project runners add write it"}
}

// updateProjectRunners validates every tracked runner before replacing any
// file. This keeps a local customization from being partly overwritten. A
// declared host whose runner was never laid down in this clone is reported,
// not refused: a shared profile may declare a host that only some clones keep,
// and blocking the live host's update over it left the runner stale for
// everyone. Only a profile with no runner at all has nothing to update.
// checkProjectRunnerUpdates answers what an update would do and writes nothing.
// A launch whose preflight program demands a clean tree is refused after an
// ordinary update rewrites a tracked runner, and until now the only way to
// learn that was to have it happen.
func checkProjectRunnerUpdates(root string, hosts ...projectHost) (updated, missing []string, err error) {
	if _, err := os.Lstat(filepath.Join(root, ".prifly-runner-update.lock")); err == nil {
		return nil, nil, refusal("project_runner_conflict", "runner update is in progress; retry after it completes")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	return checkProjectRunnerUpdatesUnlocked(root, hosts...)
}

func checkProjectRunnerUpdatesUnlocked(root string, hosts ...projectHost) (updated, missing []string, err error) {
	assets, err := projectRunnerAssets()
	if err != nil {
		return nil, nil, err
	}
	updated, missing = []string{}, []string{}
	for _, host := range hosts {
		if err := checkProjectRunnerRoot(root, host); err != nil {
			return nil, nil, err
		}
		skillRoot := projectRunnerPath(root, host)
		data, err := runnerReadFile(skillRoot, "SKILL.md")
		if errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, host.ID)
			continue
		}
		if err != nil {
			return nil, nil, projectRunnerConflict(host)
		}
		if !projectRunnerSkillAccepted(host, string(data)) {
			return nil, nil, projectRunnerConflict(host)
		}
		changed, _, err := inspectRunnerAssets(skillRoot, assets)
		if err != nil {
			return nil, nil, err
		}
		if changed || string(data) != projectRunnerSkill(host) {
			updated = append(updated, host.ID)
		}
	}
	return updated, missing, nil
}

func updateProjectRunners(root string, hosts ...projectHost) (updated, missing []string, err error) {
	unlock, err := lockProjectRunners(root)
	if err != nil {
		return nil, nil, err
	}
	defer unlock()
	updated, missing, err = checkProjectRunnerUpdatesUnlocked(root, hosts...)
	if err != nil {
		return nil, nil, err
	}
	if len(hosts) != 0 && len(missing) == len(hosts) {
		return nil, nil, refusal("project_runner_missing", "project runners update requires "+filepath.ToSlash(filepath.Join(hosts[0].SkillsRoot, "prifly-run", "SKILL.md")))
	}
	assets, err := projectRunnerAssets()
	if err != nil {
		return nil, nil, err
	}
	completed := []string{}
	for _, host := range hosts {
		if !slices.Contains(updated, host.ID) {
			continue
		}
		skillRoot := projectRunnerPath(root, host)
		_, previous, err := inspectRunnerAssets(skillRoot, assets)
		if err == nil {
			err = installRunnerBundle(skillRoot, host, assets, previous)
		}
		if err != nil {
			return nil, nil, refusal("project_runner_conflict", fmt.Sprintf("runner bundle update failed for %s; already updated hosts: %v; %v", host.ID, completed, err))
		}
		completed = append(completed, host.ID)
	}
	return updated, missing, nil
}

func replaceProjectFile(path string, contents []byte, mode os.FileMode) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".prifly-profile-")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if _, err := temporary.Write(contents); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Chmod(mode); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryName, path)
}

func writeProjectRunners(root string, hosts ...projectHost) error {
	for _, host := range hosts {
		parent := filepath.Dir(projectRunnerPath(root, host))
		if err := os.MkdirAll(parent, 0755); err != nil {
			return err
		}
		runner := projectRunnerPath(root, host)
		// Mkdir makes an existing project skill a conflict instead of silently
		// replacing instructions the team has reviewed.
		if err := os.Mkdir(runner, 0755); err != nil {
			if errors.Is(err, os.ErrExist) {
				return projectRunnerConflict(host)
			}
			return err
		}
		skill := projectRunnerSkill(host)
		if err := os.WriteFile(filepath.Join(runner, "SKILL.md"), []byte(skill), 0644); err != nil {
			return err
		}
		assets, err := projectRunnerAssets()
		if err != nil {
			return err
		}
		if err := installRunnerBundle(runner, host, assets, nil); err != nil {
			return refusal("project_runner_conflict", fmt.Sprintf("runner bundle install failed for %s at %s: %v", host.ID, runner, err))
		}
	}
	return nil
}

func writeProjectProfile(profile, authority, executable string, hosts ...projectHost) error {
	parent := filepath.Dir(profile)
	temporary, err := os.MkdirTemp(parent, ".prifly-profile-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	for _, directory := range []string{"workflows"} {
		if err := os.Mkdir(filepath.Join(temporary, directory), 0755); err != nil {
			return err
		}
	}
	profileSource := projectProfileSource
	if len(hosts) != 0 {
		profileSource += "hosts:\n"
		for _, host := range hosts {
			profileSource += "  " + host.ID + ": " + host.SkillsRoot + "\n"
		}
	}
	for _, file := range []struct {
		name, content string
	}{{"project.yaml", profileSource}, {".gitignore", "local.yaml\n"}, {"local.example.yaml", projectLocalExample}} {
		if err := os.WriteFile(filepath.Join(temporary, file.name), []byte(file.content), 0644); err != nil {
			return err
		}
	}
	if err := writeProjectLocal(temporary, authority, executable); err != nil {
		return err
	}
	// Mkdir is the no-overwrite commit point. Rename could replace an empty
	// profile directory another developer or process created after validation.
	if err := os.Mkdir(profile, 0755); err != nil {
		if errors.Is(err, os.ErrExist) {
			return refusal("project_profile_conflict", "existing .prifly profile was not overwritten")
		}
		return err
	}
	entries, err := os.ReadDir(temporary)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := os.Rename(filepath.Join(temporary, entry.Name()), filepath.Join(profile, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func writeProjectLocal(profile, authority, executable string) error {
	path := filepath.Join(profile, "local.yaml")
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return refusal("project_local_conflict", "existing .prifly/local.yaml was not overwritten")
	}
	if err != nil {
		return err
	}
	if _, err := file.WriteString(projectLocalSource(authority, executable)); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
