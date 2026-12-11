# Spec Delta

## MODIFIED Requirements

### Requirement: The fake replaces the app's store

The fake SHALL replace whichever instance the app's `default` names, keep values in the process like `memory` until a
test changes its behaviour, and let a test make every store call fail with an error it chooses.

#### Scenario: A failing store reaches the caller

- **WHEN** an app wired with the fake has the fake fail with an error and reads a key
- **THEN** the read returns an error matching the test's error
