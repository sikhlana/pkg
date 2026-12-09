# Spec Delta

## MODIFIED Requirements

### Requirement: The set of runners is checked before the app starts

Running an app with no runners SHALL fail with the module's no-runners error. Two runners with the same name SHALL fail with its duplicate-runner error, and a runner with an empty name or no function with its invalid-runner error. Each failure SHALL happen before any OnStart hook runs, and SHALL also match the module's check error.

#### Scenario: No runners
- **WHEN** an app registers no runners and has an OnStart hook
- **THEN** running it fails with an error matching the no-runners error and the check error, and the hook never runs

#### Scenario: A duplicate name
- **WHEN** two runners are registered under the name `api`
- **THEN** running the app fails with an error matching the duplicate-runner error and the check error, naming `api`

#### Scenario: An invalid runner
- **WHEN** a runner is registered with an empty name, or without a function
- **THEN** running the app fails with an error matching the invalid-runner error and the check error

### Requirement: A panicking runner is a crash, and the app still stops cleanly

A panic in a runner SHALL be recovered and counted as that runner's crash, with an error naming the runner and the panic's value and matching the module's panicked error. A runner that exits without returning, through `runtime.Goexit`, SHALL count as a crash the same way, with an error naming the runner and matching the module's exited error. The other runners SHALL be stopped and the OnStop hooks SHALL run, as for any crash.

#### Scenario: A panic
- **WHEN** the runner `worker` panics with the value `boom` while another runner waits on its context
- **THEN** the other runner is cancelled, the OnStop hooks run, and the result names `worker` and `boom` and matches the panicked error

#### Scenario: An exit through Goexit
- **WHEN** the runner `worker` calls `runtime.Goexit` while another runner waits on its context
- **THEN** the other runner is cancelled, the OnStop hooks run, and the result names `worker` as having exited without returning and matches the exited error
