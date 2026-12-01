## Why

A worker can return an echo that differs from the typed answer Core accepted. Issue #31 needs a graph route based on the answer in the Run's ledger.

## What Changes

- Add a choice operand bound to the decision definition and its requesting step within the current workflow invocation.
- Record the exact decision evidence in the choice event. Keep the normal admission checks on the selected route.

## Capabilities

### New Capabilities

### Modified Capabilities

- `run-decisions`: Read an accepted runtime answer as a typed choice operand.
- `workflow-and-context`: Declare the source in a revision 9 choice.
- `published-contracts`: Publish WorkflowRevisionV9 and ChoiceDecisionV2.

## Impact

Core compiler, project compile/start, choice evaluation, public schemas, authoring examples and release acceptance.
