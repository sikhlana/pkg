## ADDED Requirements

### Requirement: Execute runs the command tree under the caller's context

Execute SHALL run the root of the command tree it's given with the caller's context, and every command in the tree SHALL observe that context's values and cancellation, even when the tree has been executed before.

#### Scenario: Cancellation reaches commands
- **WHEN** the caller cancels its context while a command runs
- **THEN** the command observes the cancellation through its context

## MODIFIED Requirements

### Requirement: Execute turns a command's error into an exit code

Execute SHALL return 0 when the command succeeds. When the error chain contains an exit error, it SHALL return that error's code, or 1 if the code is outside 1 to 255: zero would report success, and Unix truncates an exit code to its low 8 bits. When the chain contains no exit error but contains the module's signal error, it SHALL return 128 plus the signal's number, as a shell reports a process a signal ended, or 1 when the signal has no number. It SHALL return 1 for any other error.

#### Scenario: Success
- **WHEN** the command returns no error
- **THEN** Execute returns 0

#### Scenario: Plain error
- **WHEN** the command returns an error that carries no exit code
- **THEN** Execute returns 1

#### Scenario: Wrapped exit code
- **WHEN** the command returns an error wrapping an exit error with code 7
- **THEN** Execute returns 7

#### Scenario: Zero code can't report success
- **WHEN** the command returns an exit error with code 0
- **THEN** Execute returns 1

#### Scenario: Code that would truncate to zero
- **WHEN** the command returns an exit error with code 256
- **THEN** Execute returns 1

#### Scenario: Interrupted by SIGINT
- **WHEN** the command returns an error wrapping the signal error for SIGINT
- **THEN** Execute returns 130

#### Scenario: Stopped by SIGTERM
- **WHEN** the command returns an error wrapping the signal error for SIGTERM
- **THEN** Execute returns 143

#### Scenario: An exit code wins over a signal
- **WHEN** the command returns an error wrapping both an exit error with code 3 and the signal error for SIGINT
- **THEN** Execute returns 3

#### Scenario: Context reaches commands
- **WHEN** the caller passes a context carrying a value
- **THEN** the command observes that value through its context

#### Scenario: Reused command tree
- **WHEN** the caller executes the same tree twice, with a different context each time
- **THEN** the second run's commands observe the second context

#### Scenario: Given a subcommand
- **WHEN** the caller passes a subcommand instead of the root
- **THEN** Execute runs the root, and whichever command the arguments select observes the caller's context
