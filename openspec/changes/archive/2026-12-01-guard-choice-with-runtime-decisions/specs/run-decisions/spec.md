## ADDED Requirements

### Requirement: A choice reads the scoped runtime decision record

Core SHALL resolve a runtime decision operand only from the sealed catalogue and the newest matching ledger record of the accepted Attempt for the declared step in the same Run and workflow invocation. A missing, pending, closed, inapplicable or stale answer supplies no value. A worker output cannot supply this operand.

#### Scenario: The worker echoes a different answer

- **WHEN** the accepted Attempt has a recorded false answer and its output says true
- **THEN** a choice comparing the decision with true takes its declared false route
- **AND** a recorded true selects the declared true route under normal admission

#### Scenario: A prior answer has a different scope

- **WHEN** only another invocation, Run or superseded Attempt has an answer
- **THEN** equality yields unknown and the choice uses its unknown handler or fails with condition_unknown

#### Scenario: The same attempt asks twice

- **WHEN** the accepted Attempt asks the same applicable decision more than once
- **THEN** Core uses the newest matching ledger record in that Attempt
- **AND** a pending or closed record supplies no value even when an older record contains an answer
