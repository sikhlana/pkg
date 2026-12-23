## ADDED Requirements

### Requirement: A one-shot runner fails when the caller interrupts it

A runner SHALL be registrable as one-shot, by constructor or as a ready function. A one-shot runner returning nil SHALL count as clean, and so SHALL one returning its context's error after another runner's return stopped it. When the caller's context ended, cancelled or past its deadline, before another runner's return stopped a one-shot runner, any return but nil SHALL count as a crash that matches the module's interrupted error and the context's cause, and wraps what the runner returned.

#### Scenario: Interrupted by the caller
- **WHEN** the caller cancels its context with the cause `interrupt signal received` while the one-shot runner `publish` waits on its context, and `publish` then returns its context's error
- **THEN** the result names `publish` and matches both the interrupted error and that cause with `errors.Is`, and a record at Error names `publish` and the cause `interrupt signal received`

#### Scenario: The caller's deadline
- **WHEN** the caller's deadline passes while a one-shot runner waits on its context, and the runner then returns its context's error
- **THEN** the result matches the interrupted error and `context.DeadlineExceeded`

#### Scenario: Interrupted, returning its own error
- **WHEN** the caller cancels its context while a one-shot runner works, and the runner returns the error `publishing logger: request cancelled`
- **THEN** the result matches the interrupted error and that error

#### Scenario: Finished despite the interruption
- **WHEN** the caller cancels its context while a one-shot runner works, and the runner returns nil
- **THEN** the result is nil

#### Scenario: Stopped by another runner
- **WHEN** another runner returns nil first, and the one-shot runner then returns its context's error
- **THEN** the result is nil

#### Scenario: Stopped by another runner, returning the cause
- **WHEN** another runner returns nil first, and a one-shot runner and a plain runner then each return their context's cause wrapped in an error of their own
- **THEN** the result is nil

#### Scenario: A panic during an interruption
- **WHEN** the caller cancels its context while a one-shot runner works, and the runner then panics
- **THEN** the result matches the panicked error and not the interrupted error

#### Scenario: A plain runner keeps its clean ending
- **WHEN** the caller cancels its context and a runner not registered as one-shot returns its context's error
- **THEN** the result is nil

### Requirement: A crash's error names the runner, and the result joins every crash

The error returned for a crash SHALL name the runner and wrap the runner's error. The result SHALL be nil when every outcome is clean, and every crash error joined otherwise.

#### Scenario: Two crashes
- **WHEN** the runner `api` returns one error and the runner `worker` returns another
- **THEN** the result names both runners and matches each error with `errors.Is`

## RENAMED Requirements

- FROM: `### Requirement: A start ended by the caller's context returns nil`
- TO: `### Requirement: A start ended by the caller's context is clean unless one-shot work was waiting`

## MODIFIED Requirements

### Requirement: Each runner's outcome is clean or a crash

A runner returning nil SHALL count as clean. A runner returning its context's own error SHALL count as clean once that context is done, whether the first return or the caller cancelled it or the caller's deadline passed, unless it's a one-shot runner the caller stopped. The same error returned while the context is live, and any other error, SHALL count as a crash.

#### Scenario: Everything clean
- **WHEN** one runner returns nil and the others return `context.Canceled` after being cancelled
- **THEN** the result is nil

#### Scenario: A crash
- **WHEN** the runner `api` returns an error
- **THEN** the result names `api` and matches that error with `errors.Is`

#### Scenario: An early cancellation error
- **WHEN** a runner returns `context.Canceled` while the runners' context is still live
- **THEN** it counts as a crash

#### Scenario: The caller's deadline
- **WHEN** the caller's context has a deadline and every runner returns its context's error once the deadline passes
- **THEN** the result is nil

#### Scenario: An early deadline error
- **WHEN** a runner returns `context.DeadlineExceeded` while the runners' context is still live
- **THEN** it counts as a crash

#### Scenario: An exit code survives
- **WHEN** a runner returns an error wrapping a value of an error type the caller defines
- **THEN** the result exposes that value through `errors.As`

### Requirement: A start ended by the caller's context is clean unless one-shot work was waiting

If the start fails because the caller's context ended, cancelled or past its deadline, the result SHALL be nil, unless the app registers a one-shot runner: then its work never ran, and the result SHALL match the module's interrupted error and the context's cause. A start failure with any other cause SHALL be returned, even if the caller's context has ended since.

#### Scenario: Cancelled during start
- **WHEN** the caller's context is cancelled while an OnStart hook waits on its context
- **THEN** the result is nil, and no runner starts

#### Scenario: The caller's deadline during start
- **WHEN** the caller's context reaches its deadline while an OnStart hook waits on its context, with a longer start timeout
- **THEN** the result is nil, and no runner starts

#### Scenario: Cancelled during start with a one-shot runner
- **WHEN** the app registers a one-shot runner, and the caller cancels its context with the cause `interrupt signal received` while an OnStart hook waits on its context
- **THEN** the result matches the interrupted error and that cause, and no runner starts

#### Scenario: Another failure after the caller ends
- **WHEN** a start fails with an error that isn't the caller's context's ending, and the caller's context has ended by the time the failure is judged
- **THEN** running the app fails with that error
