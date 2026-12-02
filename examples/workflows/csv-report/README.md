# CSV report — no AI, Git or host required

An ordinary managed workflow: **parse CSV → validate rows → write report**.
The graph, typed ports and portable execution bindings live in YAML. The small
Node worker contains only the work performed by each step, not the workflow.
Pri-Fly itself is the installed binary; neither Go nor Python is needed.

This example uses Project profile `/3`, which the public stable release carries
from 0.10.0 onward; a source build is not needed for it. Binaries older than
that do not read the profile.

When a refusal or the run itself surprises you, the
[symptom index](../../troubleshooting.md) names the field or flag behind it.

## Try it

You need Pri-Fly and Node. Start in an ordinary empty directory. Replace the
two `/absolute/...` paths below with your local paths. The state directory must
be outside the project. No repository initialization or AI skills are needed.

```sh
prifly project init --repository "$PWD" --state-root /absolute/path/to/csv-state
cp -R /absolute/path/to/prifly/examples/workflows/csv-report .prifly/workflows/
```

Declare the copied folder in `.prifly/project.yaml`. For this empty project its
complete contents are:

```yaml
schema_version: prifly-project-profile/3
packages:
  csv-report: {source: .prifly/workflows/csv-report}
launches:
  csv-report:
    title: CSV report
    description: Parse, validate and summarize a CSV file.
    kind: workflow
    workflow: .prifly/workflows/csv-report/workflow.yaml
```

Approve your installed Node binary. This machine-specific path is stored in
the ignored `.prifly/local.yaml`, never in the shared workflow:

```sh
prifly project local set --allow-executable "node=$(node -p process.execPath)"
prifly project workflows
prifly project questionnaire --launch csv-report
prifly project start --launch csv-report \
  --input csv=.prifly/workflows/csv-report/sample.csv --allow-execution
```

`--allow-execution` approves this launch's declared programs, arguments and
supporting files. It is separate from allowing a machine's `node` binary.
`process.execPath` resolves the actual Node binary, including when your terminal
uses a version-manager shim that would not work in a worker's clean environment.
Pri-Fly executes programs with the owner's permissions; this is not a sandbox.
The questionnaire has no decisions here: there is no invented brief, host,
workspace choice or AI questionnaire.

To check an edited workflow without starting a Run:

```sh
prifly project compile --package csv-report --output /absolute/path/to/new-csv-package
```

The output directory must be new and outside the project and its state directory.
Compilation validates and seals files; it does not execute the worker or install
the package into the local authority.

## Read the result

The start response includes the Run ID and its state. If it is still running,
continue the same Run with its external state directory:

```sh
prifly --project /absolute/path/to/csv-state run drive RUN_ID
prifly --project /absolute/path/to/csv-state run status RUN_ID --json
```

Copy the `run.output_artifacts.report` object from the completed response into
`report-ref.json`, then export the immutable output to a new file:

```sh
prifly --project /absolute/path/to/csv-state artifact export \
  --ref report-ref.json --output report.txt
```

For `sample.csv` the actual output is:

```text
Pri-Fly CSV report
Rows: 3
Total: 24
```

The input is an intentionally small CSV dialect: exact `name,amount` header,
1–10000 rows, unquoted ASCII names beginning with a letter, and nonnegative
integer amounts. Names may additionally contain letters, digits, spaces, `_`
and `-`. Names must be unique and amounts and total must be JavaScript-safe
integers. CRLF and LF endings are accepted. This is not a general CSV parser.
Malformed input or duplicate names ends with `rejected`, without a final report.

## What to change

- `workflow.yaml`: graph, portable bindings and package metadata.
- `steps/*.yaml`: typed inputs, outputs and execution contracts.
- `schemas/rows.yaml`: intermediate data contract.
- `files/worker.mjs`: the three ordinary Node operations; no dependencies.

The worker reads the execution envelope from stdin and port paths from
`PRIFLY_CONTEXT_FILE`. It writes each output to its allocated slot and returns
one typed result on file descriptor 3. Pri-Fly verifies and seals those bytes.
A worker in a Run that holds a claimed repository workspace is also told where
it is (`PRIFLY_REPOSITORY_WORKSPACE`, `PRIFLY_CLAIM_ID`); this example claims
none. Port paths in the context file are relative to the attempt's workspace,
the worker's initial directory: a worker that changes into the repository
resolves them against the directory of `PRIFLY_CONTEXT_FILE` first. Machine-specific environment for a worker (`PATH`, `APP_ENV`) is set with
`prifly project local set --env NAME=VALUE`, never in the shared package.
The worker never edits the project, claims a Git worktree or invokes an AI model.

`TestCLIProjectCSVReportNoGitNoAI` exercises these shipped files through the
public CLI with an empty `PATH`, allowing Node only through its absolute path.

<a id="attachment-example"></a>
## Вложение к артефакту

Core 0.13.105+ с `artifact_attachments` позволяет приложить файл или URL к артефакту шага.
[Процедура вложения](../../operations/artifacts.md#run-attachments) показывает команду и переход к вложению в Full.

Прогон ниже использует копию CSV Workflow и добавляет тестовые вложения. Нужны Python 3, Node.js и собранный CLI.
Запустите его из корня Core.

```sh
go build -o /tmp/prifly-attachments ./cmd/prifly
python3 -B test/e2e/fixture_environment.py python3 -B \
  "$PWD/test/e2e/verify-attachments.py" /tmp/prifly-attachments
```

Скрипт вызывает `session attach`, повторяет ту же команду после удаления исходного файла и читает `artifact attachments`.
Он также проверяет, что вложение входа остаётся доступным после отказа шага, а вложение непринятого выхода скрыто.
