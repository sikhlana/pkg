# dialertest Specification

## Purpose

Gives the author of a dialer backend a suite that proves its connections behave as database drivers, brokers and HTTP clients
need, before any of them runs over it.

## Requirements

### Requirement: The suite proves a backend's connections

The suite SHALL check that a backend's connections honour read, write and past deadlines, that a read and a write whose deadline
passes each fail with an error that matches `os.ErrDeadlineExceeded` and reports a timeout, and that connections allow reads,
writes and closing at once, and end waiting calls when they're closed. Each check SHALL be a test of its own, named for what it
checks.

#### Scenario: A backend that ignores deadlines

- **WHEN** the suite runs against a backend whose connections accept a deadline and ignore it
- **THEN** it fails, naming the deadline checks, and doesn't hang

#### Scenario: A timeout of the backend's own

- **WHEN** the suite runs against a backend whose connections report a passed deadline with a timeout that doesn't match
  `os.ErrDeadlineExceeded`
- **THEN** it fails, naming that check alone

#### Scenario: A close that leaves a read waiting

- **WHEN** the suite runs against a backend whose connections, once closed, leave a waiting read as it was
- **THEN** it fails, naming that check, and doesn't hang

#### Scenario: A backend that keeps the contract

- **WHEN** the suite runs against each of dialer's own backends
- **THEN** it passes

### Requirement: The suite proves a connection's address leads back

The suite SHALL check that dialling a connection's remote address through the same backend reaches the same server.

#### Scenario: A blank address

- **WHEN** the suite runs against a backend whose connections report the address `0.0.0.0:0`
- **THEN** it fails, naming that check

### Requirement: The suite proves when a backend works

The suite SHALL check that a backend dials before it's opened and for many callers at once, that a dial ends with its context,
that a refused address fails that dial alone, that one never opened closes cleanly, and that a closed one refuses to dial.

#### Scenario: A backend that only works once opened

- **WHEN** the suite runs against a backend that fails every dial until it's opened
- **THEN** it fails, naming that check

### Requirement: The suite says what it needs

The suite SHALL take a function that returns a new, unopened backend that reaches the test process on 127.0.0.1, and SHALL
close every backend it was given by the end of the test.

#### Scenario: Nothing is left open

- **WHEN** the suite ends, whether it passed or failed
- **THEN** every backend it was given is closed
