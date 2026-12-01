## Context

The decision bridge validates typed answers and records them against an Attempt. A choice already commits its evidence and transition together against a Run version.

## Goals / Non-Goals

Expose that ledger to a choice. Keep execution permissions with admission.

## Decisions

- `$decisions.STAGE.ID` selects the accepted Attempt of that step in this invocation. A JSON Pointer can select a field. A missing field gives unknown for eq/ne and false for exists. A present JSON null remains a value.
- Read the newest record for that Attempt and definition. An absent, pending, closed or stale answer supplies no value. A sealed preanswer takes effect only after an actual request.
- A version 2 choice event identifies the catalogue, definition, producer activation, Attempt, and the ledger position and digest of the selected record. Resume of the same Run reads the committed event. A new Run starts with its own ledger. Reusing a settled choice refers to its original Run and activation.
- ForkCommand has no catalogue input. It refuses a target that requires one before creating a Run.
- Compilation checks the source stage and project catalogue. Admission checks the catalogue again, including nested workflows.

## Risks / Trade-offs

The stage qualifier requires the preparation step and choice to share an invocation. It prevents accidental reuse across retries, siblings or repeat iterations.
