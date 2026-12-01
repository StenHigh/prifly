## ADDED Requirements

### Requirement: A choice pins its runtime decision evidence

WorkflowRevisionV9 and ChoiceDecisionV2 SHALL describe the new source and its durable evidence. Each evaluated decision reference identifies its definition and any matching ledger record by position and digest. The atomic choice event retains the Run, workflow invocation, activation and selected route. Reopening a Run SHALL preserve that evidence.

#### Scenario: Reopen after selection

- **WHEN** an observer reopens a Run after the choice committed
- **THEN** the event has the same route and exact answer evidence

#### Scenario: Continue with an already settled choice

- **WHEN** a reviewed continuation reuses a completed child invocation containing a choice
- **THEN** the reused activation and source Run identify the original choice event and exact ledger record
- **AND** a fresh choice reads only the new Run's own ledger
