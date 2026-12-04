## Purpose

Liveness and readiness probes for an fx app on a dedicated health server, with readiness built from the app's own checks and the lifecycle of every server the command runs, so an orchestrator routes traffic only to an app that has started and isn't draining.

## ADDED Requirements

### Requirement: Liveness answers without running checks

A GET of `/healthz` SHALL answer 200 whenever the health server answers, and SHALL NOT run any check, so a failing dependency never fails liveness.

#### Scenario: Liveness while a check fails
- **WHEN** a check fails and `/healthz` is requested
- **THEN** the response is 200 and the check isn't run

#### Scenario: Liveness while the app drains
- **WHEN** the app's servers are draining and `/healthz` is requested
- **THEN** the response is 200

### Requirement: Readiness runs every check on each request

A GET of `/readyz` SHALL run every check on each request and answer 200 when all pass, and 503 when any fails or runs out of time. The body SHALL be JSON naming the overall status, the time of the measurement, each failed check by name with its error, the process's system information, and the component's name and version.

#### Scenario: Every check passes
- **WHEN** checks `db` and `cache` both pass and `/readyz` is requested
- **THEN** the response is 200 with a JSON body whose status is OK and which lists no failures

#### Scenario: One check fails
- **WHEN** check `db` returns an error with the message `connection refused` and `/readyz` is requested
- **THEN** the response is 503 with a JSON body whose failures map `db` to `connection refused`

#### Scenario: Checks run on every request
- **WHEN** check `db` fails, then passes, and `/readyz` is requested after each
- **THEN** the first response is 503 and the second 200

### Requirement: Each check runs within its timeout

Each check SHALL run within its own timeout, 5s unless set otherwise when the check is added. A check still running when its timeout passes SHALL count as failed with a timeout message, and the readiness response SHALL NOT wait for it beyond the timeout.

#### Scenario: A check runs out of time
- **WHEN** check `slow` is added with a 100ms timeout, blocks for 1s, and `/readyz` is requested
- **THEN** the response is 503 within about 100ms of the check starting, and its failures name `slow` with a timeout message

#### Scenario: The default timeout
- **WHEN** a check is added without a timeout
- **THEN** it counts as failed only once it has run for 5s

### Requirement: Checks are added by name

Under fx, an app SHALL add a check under a name from a constructor that may take dependencies from the graph. A constructor returning no check SHALL leave it out. A name used twice SHALL fail startup with an error naming it, and an invalid name SHALL fail startup with the module's invalid-name error.

#### Scenario: A check from a dependency
- **WHEN** an app adds check `db` from a constructor that takes the app's database client and returns its ping
- **THEN** `/readyz` runs the ping under the name `db`

#### Scenario: No check returned
- **WHEN** a check's constructor returns no check
- **THEN** `/readyz` doesn't list it, and answers 200 when the other checks pass

#### Scenario: A repeated name
- **WHEN** two checks are added under the name `db`
- **THEN** startup fails with an error naming `db`

#### Scenario: An invalid name
- **WHEN** a check is added under the name `db:primary`
- **THEN** startup fails with an error matching the invalid-name error

### Requirement: Readiness follows every server the command runs

Every httpserver server the command runs SHALL add a check named `httpserver:<name>` that fails unless that server reports itself ready, so readiness fails before the servers serve and from the moment they start draining. Servers the command doesn't run, and the health server itself, SHALL NOT add one.

#### Scenario: Ready once every server serves
- **WHEN** a command runs servers `api` and `admin`, both are serving, and the app's checks pass
- **THEN** `/readyz` answers 200

#### Scenario: Not ready while a server drains
- **WHEN** server `api` has a drain delay and its context has ended, and `/readyz` is requested within the delay
- **THEN** the response is 503 and its failures name `httpserver:api`, while `api` still serves requests

#### Scenario: Servers the command doesn't run
- **WHEN** an app provides server `admin` but the command runs only the health server and `api`
- **THEN** `/readyz` lists no check for `admin`

### Requirement: The health server is the module's own

The health server SHALL take its listen settings from the module's config, validated as httpserver validates a server's config and reported under that config's key, and SHALL be built without the app's httpserver Provider, so a decoration of that Provider SHALL NOT apply to it. Its records SHALL carry the server name `httphealth`.

#### Scenario: Settings from the module's config
- **WHEN** the module's config sets host `127.0.0.1` and port 9090
- **THEN** the health server listens on 127.0.0.1:9090

#### Scenario: An invalid config
- **WHEN** the module's config sets port 70000
- **THEN** validating it reports the port under the config's key

#### Scenario: App-wide decorations don't reach it
- **WHEN** an app decorates the httpserver Provider to wrap every server's handler
- **THEN** requests to the health server don't pass through the wrap

### Requirement: The health server runs only where a command opts in

The health server SHALL be built, bound and served only in a command that opts in to running it. It SHALL bind its address while the app starts, so a bind failure fails startup with an error naming the address, and a started app answers probes.

#### Scenario: A command that doesn't opt in
- **WHEN** a command lists the module but doesn't opt in to running the health server
- **THEN** no health server binds and no check runs

#### Scenario: A bind failure
- **WHEN** the health server's port is already in use and the app starts
- **THEN** startup fails with an error naming the address

### Requirement: The health server stops last

Once its context ends, the health server SHALL keep answering until every server the command runs has signalled it's done, and only then drain and return. Probes SHALL see readiness fail, not a refused connection, for as long as any other server is still serving or draining.

#### Scenario: Answering through another server's drain
- **WHEN** server `api` has a drain delay of 2s, the app is told to stop, and `/readyz` is requested 1s later
- **THEN** the health server answers 503

#### Scenario: Stopping after the others
- **WHEN** the app is told to stop and every other server has finished draining
- **THEN** the health server drains and its runner returns, and the app stops

#### Scenario: Nothing else running
- **WHEN** a command runs only the health server and the app is told to stop
- **THEN** the health server drains at once

### Requirement: Component identity is developer wiring

The component's name and version reported by `/readyz` SHALL be set as developer wiring, not operator config. A component without them set SHALL report them empty.

#### Scenario: Name and version set
- **WHEN** an app sets the component name `notary` and version `1.4.0`
- **THEN** the `/readyz` body reports that name and version

#### Scenario: Neither set
- **WHEN** an app sets neither
- **THEN** the `/readyz` body reports an empty name and version

### Requirement: Tracing of checks is opt-in

Checks SHALL NOT be traced unless an app opts in. With tracing enabled, each readiness request SHALL record a span through the app's injected tracer provider, and enabling it without one SHALL fail startup, with a child span per check, and a failed check's span SHALL record its error. The module SHALL NOT read OpenTelemetry's global tracer provider.

#### Scenario: Off by default
- **WHEN** an app with a recording tracer provider doesn't opt in, and `/readyz` is requested
- **THEN** no span is recorded

#### Scenario: Enabled
- **WHEN** an app opts in, and `/readyz` is requested while check `db` fails
- **THEN** a span is recorded for the measurement with a child span `db` that records the error

#### Scenario: Enabled without a tracer provider
- **WHEN** an app opts in to tracing but its graph has no tracer provider
- **THEN** startup fails with an error matching the module's no-tracer-provider error

### Requirement: Usable without fx

The health checker and its handler SHALL be buildable without fx from checks given directly, and the handler SHALL serve `/healthz` and `/readyz` as it does under fx, so an app MAY mount it on a server of its own.

#### Scenario: Standalone
- **WHEN** a checker is built without fx with one passing check and its handler serves `/readyz`
- **THEN** the response is 200
