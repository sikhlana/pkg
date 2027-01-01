# Spec Delta

## ADDED Requirements

### Requirement: A client can connect through a named dialer

The config SHALL take the name of one of the app's dialers. Every connection the client makes SHALL then go through it, to each
node of a cluster and to Sentinel and the primary it names, all resolved on the dialer's far side. Unset, the client SHALL
connect directly. A name no dialer has SHALL fail the client's build under `dialer`.

#### Scenario: Through a dialer

- **GIVEN** a Redis whose name resolves only on the far side of the dialer private
- **WHEN** a client with `dialer: private` and that name as its address runs a command
- **THEN** the command succeeds

#### Scenario: A cluster behind a dialer

- **GIVEN** a cluster whose nodes announce addresses only the dialer's far side reaches
- **WHEN** a client with `dialer: private` and one of its addresses uses keys on every node
- **THEN** every command succeeds

#### Scenario: A name the process can't resolve

- **GIVEN** a process whose own resolver can't resolve the host name, and counts what it's asked
- **WHEN** a client with `dialer: private` and that name as its address is built and used
- **THEN** the command succeeds, and the process's resolver was never asked for that name

#### Scenario: A mistyped dialer

- **WHEN** a client's `dialer` names no dialer
- **THEN** its build fails, naming the key and the dialers there are, and nothing is dialled

### Requirement: TLS works the same through a dialer

With TLS enabled, a client using a dialer SHALL verify each node exactly as it does when it connects directly, within the same
connect timeout.

#### Scenario: TLS through a dialer

- **GIVEN** a Redis with TLS whose certificate names the host in the client's config
- **WHEN** a client with TLS and `dialer: private` connects
- **THEN** it connects, and with a certificate for another host it fails
