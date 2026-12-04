## ADDED Requirements

### Requirement: A choice can address a named runtime decision

A Core WorkflowRevision v9 choice SHALL accept a typed decision field qualified by producer step and decision ID. Project compile and Run start SHALL check the referenced runtime session-context definition. Older revisions retain their operand grammar.

#### Scenario: A child workflow declares a decision source

- **WHEN** a child choice reads `$decisions.prepare.allow`
- **THEN** the compiler checks the local producer and the package catalogue
- **AND** a missing or preflight-only definition is refused
