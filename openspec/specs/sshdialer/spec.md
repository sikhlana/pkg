# sshdialer Specification

## Purpose

Connects an app's clients through an SSH server, over one connection that all of a dialer's clients share and that's made again
when it's lost.

## Requirements

### Requirement: Connections go through the SSH server

A dialer on the ssh backend SHALL open connections from its SSH server's side, where host names are resolved. Its section SHALL
be an SSH client's config, with the same rules for addresses, credentials and host keys.

#### Scenario: A host only the server knows

- **GIVEN** a database whose name resolves only on the SSH server's network
- **WHEN** a client whose config gives that name connects through the dialer
- **THEN** it reaches the database

#### Scenario: Another host key than the one listed

- **WHEN** the SSH server's key isn't the one the dialer's known hosts file lists for it
- **THEN** startup fails with sshclient's changed host key error, naming the dialer, and no credentials are sent

### Requirement: A dialer has one SSH connection

Everything using a dialer SHALL share one SSH connection. Dials that need it while it's being made SHALL wait for that one
attempt, each for no longer than its own context, and one that gives up SHALL NOT end the attempt for the others.

#### Scenario: Ten dials at once

- **WHEN** ten connections are dialled at once through a dialer that hasn't connected yet
- **THEN** the SSH server sees one client, and all ten connections open

#### Scenario: An impatient dial

- **GIVEN** an SSH server slow to answer, and two dials waiting for it
- **WHEN** the first one's context ends
- **THEN** it returns at once, and the second still connects once the server answers

### Requirement: A lost SSH connection is made again by the next dial

After its SSH connection is lost, a dialer SHALL connect again when something next dials, reading keys and known hosts anew. A
dial that finds the connection lost SHALL try once more on a new one. Nothing SHALL reconnect in the background.

#### Scenario: The server restarts

- **GIVEN** a Redis client with one idle connection through a dialer
- **WHEN** the SSH server restarts, and the client runs a command once it's back
- **THEN** the command succeeds, with no restart of the app

#### Scenario: The server stays down

- **WHEN** something dials while the SSH server is down
- **THEN** that dial fails, saying why, and a dial after the server is back succeeds

#### Scenario: A rotated key

- **WHEN** the key file is replaced, the server accepts only the new key, and the connection is lost
- **THEN** the next dial connects with the new key

### Requirement: A loss reads as a network failure

When the SSH connection is lost, reads and writes on the connections through it SHALL fail as network errors. A write that
failed before any of it was sent SHALL say that nothing was written, so clients retry what they retry on a direct connection.

#### Scenario: An idle pooled connection

- **GIVEN** a MySQL pool with an idle connection through a dialer whose SSH server has since restarted
- **WHEN** the app runs a query
- **THEN** the query succeeds on a new connection, and the app sees no error

### Requirement: An attempt that fails is shared, not repeated

When connecting fails, every dial waiting for that attempt SHALL get its error, and the next dial SHALL start another.

#### Scenario: Several dials while the server is down

- **WHEN** ten connections are dialled at once while the SSH server refuses connections
- **THEN** all ten fail with the same cause, and the server was tried once

### Requirement: Reconnects are logged

When a dialer connects again after a loss, it SHALL log one record through the app's logger, with the dialer's name and why the
last connection ended. No record SHALL hold a key or a passphrase.

#### Scenario: A reconnect

- **WHEN** the dialer private connects again after its server restarted
- **THEN** one record names private and why the connection was lost

### Requirement: SSH timeouts are developer settings

The connect timeout and the keepalive interval SHALL be settings the developer gives for all of the app's ssh dialers, with
sshclient's defaults when zero. A negative one SHALL fail startup, naming its field path.

#### Scenario: A shorter keepalive

- **WHEN** the developer sets a keepalive interval of 5s and an SSH server stops answering
- **THEN** the connection counts as lost within 10s, and the next dial connects anew

#### Scenario: A negative timeout

- **WHEN** the developer sets a connect timeout of `-1s`
- **THEN** startup fails, naming `Settings.ConnectTimeout`
