## REMOVED Requirements

### Requirement: Graceful shutdown bounded by shutdown_timeout

**Reason**: Split into three requirements that each state one behaviour: the drain, bounded by the drain delay and the shutdown timeout, under the new name "Shutdown drains within the drain delay and shutdown_timeout"; requests outliving the serve context and a failure while serving stopping the command become their own, each taking the scenarios that test it.
**Migration**: None for consumers; behaviour is unchanged apart from the drain delay. See the added requirements "Shutdown drains within the drain delay and shutdown_timeout", "Requests outlive the serve context" and "A failure while serving stops the command".

## ADDED Requirements

### Requirement: Shutdown drains within the drain delay and shutdown_timeout

When a running server's context ends, it SHALL keep accepting connections for its drain delay, then stop accepting, let in-flight requests finish for up to its shutdown timeout, and return cleanly. Requests still in flight when the shutdown timeout passes SHALL have their connections closed, and serving SHALL return an error matching the shutdown-timeout sentinel, which SHALL NOT match `context.DeadlineExceeded`, so the cut requests are reported as a crash however the run ended.

#### Scenario: Draining finishes in time
- **WHEN** a request is in flight, the server's context ends, and the request finishes within the shutdown timeout
- **THEN** the request completes, new connections are refused, and serving returns without an error

#### Scenario: Draining runs out of time
- **WHEN** a request is still in flight when the shutdown timeout passes
- **THEN** its connection is closed and serving returns an error matching the shutdown-timeout sentinel and not `context.DeadlineExceeded`

#### Scenario: Connections are accepted through the drain delay
- **WHEN** a server built with a drain delay of 2s has its context end, and a client connects and sends a request 1s later
- **THEN** the request is served, and new connections are refused only once the 2s have passed

#### Scenario: No drain delay stops accepting at once
- **WHEN** a server built without a drain delay has its context end
- **THEN** new connections are refused without waiting

#### Scenario: A listener failure ends the drain delay
- **WHEN** a server built with a drain delay of 2s has its context end, and its listener fails 500ms later
- **THEN** Serve returns the listener's failure without waiting out the rest of the delay

### Requirement: Requests outlive the serve context

Requests' contexts SHALL carry the values of the context the server serves with, but SHALL NOT be cancelled when it ends.

#### Scenario: Requests see the serve context's values
- **WHEN** the context a server serves with carries a value, and a request is in flight when that context ends
- **THEN** the request's context carries the value and isn't cancelled, and the request completes

### Requirement: A failure while serving stops the command

A server that fails while serving SHALL return that failure, which stops every other runner in the command.

#### Scenario: Serve returns the listener's failure
- **WHEN** a server's listener fails while serving
- **THEN** Serve returns an error wrapping the listener's failure, not matching the shutdown-timeout sentinel

#### Scenario: One server failing stops the other
- **WHEN** a command runs servers `api` and `admin`, and `admin`'s listener fails while serving
- **THEN** `api` shuts down gracefully and the app's error names `httpserver:admin`

### Requirement: The drain delay is developer wiring

A server's drain delay SHALL be settable when the server is built, as developer wiring and not operator config, and SHALL default to zero. Under fx, a decoration of the Provider that adds the setting SHALL apply it to every server within the decoration's reach. A server's config SHALL NOT accept a drain delay. A negative drain delay SHALL fail the build with an error matching an exported sentinel. The shutdown timeout SHALL start once the drain delay has passed, so the two add up.

#### Scenario: The delay is set at build time
- **WHEN** a server is built with a drain delay of 5s
- **THEN** it keeps accepting for 5s after its context ends, then drains

#### Scenario: Through a decoration
- **WHEN** an app decorates the Provider to set a drain delay, and server `api` is built by the module
- **THEN** `api` keeps accepting for that delay after its context ends

#### Scenario: A drain delay in the config file
- **WHEN** the config file sets `drain_delay` in a server's section
- **THEN** loading the config fails naming the key as unknown

#### Scenario: A negative delay fails the build
- **WHEN** a server is built with a drain delay of -1s
- **THEN** the build fails with an error matching the negative-drain-delay sentinel

### Requirement: A server reports whether it's ready

A server SHALL report itself ready only while it serves: after Serve has taken its listener and before its context ends. From the moment its context ends until Serve returns, through the drain delay and the drain, it SHALL report an error matching an exported draining sentinel. At any other time, before serving or once stopped, it SHALL report an error matching an exported not-serving sentinel. Asking SHALL be safe from any goroutine and SHALL NOT block on requests in flight.

#### Scenario: Not ready before serving
- **WHEN** a server has been built, or has bound its listener without serving yet
- **THEN** it reports an error matching the not-serving sentinel

#### Scenario: Ready while serving
- **WHEN** a server is serving and its context hasn't ended
- **THEN** it reports no error

#### Scenario: Not ready through the drain
- **WHEN** a server built with a drain delay has its context end, and is asked within the delay and again while requests drain
- **THEN** both times it reports an error matching the draining sentinel, while still serving requests

#### Scenario: Not ready after a listener failure
- **WHEN** a server's listener fails while serving and Serve returns
- **THEN** it reports an error matching the not-serving sentinel

#### Scenario: Not ready once drained
- **WHEN** a server's context ends and Serve returns after the drain
- **THEN** it reports an error matching the not-serving sentinel

### Requirement: A server signals when it's done

A server SHALL signal once it's done: when Serve has returned, however it ended, or when Close has released a listener Serve never took over. The signal SHALL be observable by any number of goroutines, SHALL fire once, and SHALL stay fired. A server that never served SHALL NOT signal until Close has released its listener, and a server that never bound SHALL NOT signal at all.

#### Scenario: Done after a drain
- **WHEN** a serving server's context ends and its drain finishes
- **THEN** the done signal fires once Serve has returned

#### Scenario: Done after Close of an unserved listener
- **WHEN** a server bound its listener, never served, and Close is called
- **THEN** the done signal fires

#### Scenario: Not done while serving
- **WHEN** a server is serving, or is within its drain delay
- **THEN** the done signal hasn't fired

#### Scenario: Not done when never bound
- **WHEN** a server is built and Close is called without Listen
- **THEN** the done signal hasn't fired

### Requirement: Servers a command runs join a group

Under fx, every server a command opts in to running SHALL be added, with its name, to an exported group, and no server the command doesn't run SHALL be. A server SHALL be added only when the command runs it, so a command that runs no servers adds nothing to the group.

#### Scenario: Only run servers are listed
- **WHEN** an app provides servers `api` and `admin` and a command opts in to running only `api`
- **THEN** the group holds `api` alone, with its name

#### Scenario: A command that runs no servers
- **WHEN** a command opts in to running no servers
- **THEN** the group is empty
