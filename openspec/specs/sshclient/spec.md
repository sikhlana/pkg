# sshclient Specification

## Purpose

Connects to SSH servers from operator config, with the server's host key checked, runs commands on them with their
arguments quoted, and opens network connections through them, for an fx app or by hand.

## Requirements

### Requirement: Config validation

The config SHALL take addresses, a user, a private key with an optional passphrase, an agent socket path, a known hosts
file and a flag that turns host key checks off. Validation SHALL fail for no addresses, an address without a host or a
port from 1 to 65535, no user, neither a key nor an agent, or a passphrase without a key, reporting every problem at
once, each under its key, and reading no file.

#### Scenario: Every problem at once
- **WHEN** a config has no addresses, no user and neither a key nor an agent
- **THEN** validating it reports all three

#### Scenario: An address without a port
- **WHEN** the config lists `bastion.test`
- **THEN** validating it fails under `addrs[0]`

#### Scenario: A passphrase without a key
- **WHEN** a config sets `agent_socket_path` and `passphrase`, and no `key`
- **THEN** validating it fails under `passphrase`

### Requirement: Host keys are checked

A connection SHALL be made only when the known hosts file lists the server's host key for the address, as the config
gives it, port included, or trusts for it the certificate authority that signed the server's host certificate. An
unknown, changed or revoked key SHALL fail the connection before any credential is sent.

#### Scenario: A known host
- **WHEN** the known hosts file lists the server's key for the configured address
- **THEN** the connection is made

#### Scenario: Listed for another port
- **WHEN** the known hosts file lists the server's key for its host on port 22, beside a pattern for other hosts, and the
  config gives port 2222
- **THEN** connecting fails, naming the address

#### Scenario: A certificate authority
- **WHEN** the known hosts file trusts a certificate authority for the address, and the server presents a host
  certificate that authority signed
- **THEN** the connection is made

#### Scenario: An authority with another type of key
- **WHEN** the authority's key is RSA and the host certificate it signed is for an Ed25519 key
- **THEN** the connection is made

### Requirement: Host key failures are told apart

A host key refused because the file lists none for the address, because it lists others, or because the key is revoked
SHALL each fail with an exported sentinel of its own, so a caller can tell a host to add from a possible attack. The
error SHALL name the address.

#### Scenario: An unknown host
- **WHEN** the known hosts file has no entry for the address
- **THEN** connecting fails with the unknown sentinel

#### Scenario: A changed key
- **WHEN** the known hosts file lists a different key of the same type for the address
- **THEN** connecting fails with the changed sentinel, and the server sees no authentication attempt

#### Scenario: Another authority's certificate
- **WHEN** the known hosts file trusts one authority for the address, and the server's certificate is signed by another
- **THEN** connecting fails with the changed sentinel

#### Scenario: A revoked key
- **WHEN** the known hosts file both lists the server's key for the address and marks it revoked
- **THEN** connecting fails with the revoked sentinel

#### Scenario: A revoked authority
- **WHEN** the known hosts file trusts an authority for the address and marks its key revoked, and the server presents a
  certificate it signed
- **THEN** connecting fails with the revoked sentinel

### Requirement: Any one listed key type is enough

When the known hosts file lists only some of a server's host key types, the connection SHALL be made with a listed one.
When the file also trusts an authority for the address, a server's certificate SHALL be what's checked, and the key it
certifies when the certificate isn't accepted. A signature algorithm that's considered insecure SHALL NOT be accepted
for a checked host key, whether the server signs with it or an authority signed the server's certificate with it.

#### Scenario: One of several types listed
- **WHEN** a server has ECDSA and Ed25519 host keys and the known hosts file lists only the Ed25519 one
- **THEN** the connection is made

#### Scenario: None of the listed types
- **WHEN** the known hosts file lists only an Ed25519 key for the address and the server has only an ECDSA one
- **THEN** connecting fails with an exported sentinel, naming the types on each side

#### Scenario: Another type listed beside an authority
- **WHEN** the known hosts file trusts one authority for the address and lists the server's ECDSA key, and the server
  presents another authority's certificate for its Ed25519 key
- **THEN** connecting fails with the changed sentinel, as it does with OpenSSH

#### Scenario: An insecure signature
- **WHEN** the known hosts file lists a server's RSA key and the server signs only with SHA-1
- **THEN** connecting fails with that sentinel

#### Scenario: A certificate signed insecurely
- **WHEN** a trusted authority signed the server's host certificate with SHA-1
- **THEN** connecting fails

### Requirement: Turning host key checks off is explicit

The known hosts file SHALL be required unless the config turns host key checks off, and setting both SHALL fail
validation. Every connection made with the checks off SHALL be logged as a warning naming the address.

#### Scenario: No known hosts file
- **WHEN** a config sets neither `known_hosts_file` nor `insecure_ignore_host_key`
- **THEN** validating it fails under `known_hosts_file`

#### Scenario: Both set
- **WHEN** a config sets both
- **THEN** validating it fails under `known_hosts_file` with an exported sentinel

#### Scenario: Checks turned off
- **WHEN** a client connects with `insecure_ignore_host_key` on to a server whose key is listed nowhere
- **THEN** the connection is made and a warning naming the address is logged

### Requirement: The key and the agent are both offered

With a key and an agent both configured, a connection SHALL offer the key first, then the agent's keys, until the server
accepts one. An agent that can't be reached, or doesn't list its keys in time, SHALL fail connecting as a whole, naming
its socket path, without trying another address.

#### Scenario: Only the agent's key is accepted
- **WHEN** a config has a key the server doesn't accept and an agent holding one it does
- **THEN** the connection is made

#### Scenario: An agent that isn't there
- **WHEN** nothing listens at `agent_socket_path`, and the config also has a key the server accepts
- **THEN** connecting fails, naming the path, and no server is dialled

### Requirement: Rotated files are picked up by the next connection

The key, its passphrase and the known hosts file SHALL be read for each connection, so one made after a file changes uses
its new contents. A key that can't be read or parsed, or a known hosts file that can't be read or holds no valid line,
SHALL fail the connection, naming the file.

#### Scenario: A rotated key
- **WHEN** the key file is replaced, the server accepts only the new key, and a client connects again from the same config
- **THEN** the connection is made

#### Scenario: A missing key file
- **WHEN** `key` names a file that doesn't exist
- **THEN** connecting fails with an error naming the file and matching `fs.ErrNotExist`

### Requirement: Credentials stay out of errors and records

No error and no log record SHALL contain the private key, its passphrase or any part of them.

#### Scenario: A wrong passphrase
- **WHEN** a client connects with an encrypted key and the wrong passphrase
- **THEN** the error says the key can't be read and contains neither the key nor the passphrase

### Requirement: Addresses are tried in turn

Connecting SHALL try the configured addresses in order until one connects, going on to the next whatever the server or
the network did to make one fail. When none does, the error SHALL name every address with its own cause. When a later
one does, each earlier failure SHALL be logged as a warning naming its address.

#### Scenario: The first host is down
- **WHEN** a config lists an address nothing listens on, then a reachable one
- **THEN** the client is connected to the second, and a warning names the first

#### Scenario: Every host is down
- **WHEN** nothing listens on either of two configured addresses
- **THEN** connecting fails with an error naming both

### Requirement: Connecting is bounded

The connect timeout SHALL bound each address's whole attempt: opening the connection, the SSH handshake, and
authentication with any wait for the agent. The caller's context ending SHALL end connecting at once. Neither SHALL
depend on the server, the agent or a connection's own close answering.

#### Scenario: A server that accepts and says nothing
- **WHEN** a server accepts the TCP connection and never answers
- **THEN** connecting fails once the connect timeout has passed

#### Scenario: An agent that never signs
- **WHEN** the agent lists its keys, then never answers a request to sign
- **THEN** connecting fails once the connect timeout has passed

#### Scenario: The context ends first
- **WHEN** the caller's context is cancelled with a cause during the handshake
- **THEN** connecting returns at once with an error matching both `context.Canceled` and the cause

### Requirement: Timeouts are developer settings

The connect timeout and the keepalive interval SHALL come from the developer's settings, never operator config, and
SHALL default to 10s and 15s when zero. A negative one SHALL fail connecting, naming its field path.

#### Scenario: A negative timeout
- **WHEN** the settings give a connect timeout of `-1s`
- **THEN** connecting fails, naming `Settings.ConnectTimeout`

#### Scenario: Not operator config
- **WHEN** an operator's config file sets `connect_timeout` in the client's section
- **THEN** loading the file fails, naming the unknown key

### Requirement: A dead connection is noticed

A connected client SHALL ask the server for a sign of life at the keepalive interval, and SHALL close the connection and
log a warning when an interval passes with no answer. Keepalives can't be turned off.

#### Scenario: The server stops answering
- **WHEN** the network drops everything from the server without closing the connection
- **THEN** within two intervals the client counts the connection as lost and a warning is logged

#### Scenario: An idle connection
- **WHEN** nothing uses a connection for many intervals and the server answers
- **THEN** the connection stays open

### Requirement: The end of a connection is told plainly

Once a connection is lost, by a failed keepalive, the network or the server, waiting on the client SHALL return an
error matching an exported sentinel. So SHALL every command running, every later command and every connection being
opened through it then or later, unless its context has ended. Once the caller has closed the client, waiting SHALL
return no error, and the rest SHALL fail with a sentinel of their own, unless their context has ended.

#### Scenario: Lost while a command runs
- **WHEN** the server stops answering while a command runs
- **THEN** running it and waiting on the client both return the lost sentinel once the keepalive fails, without waiting
  for the server

#### Scenario: Dropped while in use
- **WHEN** the server closes the connection while one command runs, another is starting and a connection through it is
  opening
- **THEN** all three fail with the lost sentinel

#### Scenario: Closed twice
- **WHEN** the caller closes a client twice, or closes one whose connection was lost
- **THEN** closing returns no error, and waiting on the lost one still returns the lost sentinel

#### Scenario: Used after closing
- **WHEN** the caller closes a client, then runs a command on it
- **THEN** waiting returned no error, and running fails with the closed sentinel

### Requirement: A connection never reconnects

A client SHALL be one connection. Once it ends, for any reason, it SHALL stay ended, and the caller connects again for
another. The caller SHALL close the client, and the module SHALL register no lifecycle hook for it.

#### Scenario: Closed by the server
- **WHEN** the server closes the connection, then accepts new ones
- **THEN** running a command on the client fails, and the server sees no new connection from it

### Requirement: A client is safe for concurrent use

Several goroutines SHALL be able to run commands and open connections on one client at once, each command in a session
of its own.

#### Scenario: Commands at once
- **WHEN** ten goroutines each run `echo` with their own number on one client
- **THEN** each gets its own number back

### Requirement: Command arguments are quoted

Running a command SHALL pass every argument to the remote POSIX shell quoted, so the program receives exactly the
arguments given. A command with no arguments at all SHALL fail with an exported sentinel, without reaching the server.

#### Scenario: Shell syntax in an argument
- **WHEN** a client runs `echo` with the argument `$(id); echo 'x'`
- **THEN** the output is `$(id); echo 'x'` and nothing else runs

#### Scenario: An empty argument
- **WHEN** a client runs a program with an empty argument between two others
- **THEN** the program receives three arguments

### Requirement: A command's input and output are the caller's

A command SHALL read its standard input from the caller's reader and write its output and errors to the caller's writers,
when given. Output with no writer SHALL be discarded. One writer given for both, of a type that can be compared, SHALL
never be written to by two goroutines at once.

#### Scenario: Input and output
- **WHEN** a client runs `cat` with a reader holding `hello` and a writer for its output
- **THEN** the writer holds `hello`

#### Scenario: One buffer for both
- **WHEN** a program writes to its output and its errors at once, and the caller gave one buffer for both
- **THEN** the buffer holds everything written, with no data race

### Requirement: A failing writer ends the command

When one of the caller's writers returns an error, running the command SHALL stop it as if its context had ended, and
SHALL return an error matching the writer's. A writer that returns another count than the bytes it was given SHALL be taken
for one that failed.

#### Scenario: A writer that fails
- **WHEN** a program writes without stopping to a writer that returns an error
- **THEN** running it returns an error matching the writer's, and the connection stays usable

#### Scenario: A writer that counts too much
- **WHEN** a program writes without stopping to a writer that adds a prefix and counts it
- **THEN** running it returns an error that says so, and the connection stays usable

### Requirement: A failed command says why

A command that exits with a status other than zero SHALL return an error carrying the status and naming the program, but
not its arguments, which may hold secrets. When the caller gave no writer for the command's errors, the error SHALL end
with the last of them, at most 4 KiB.

#### Scenario: A failing command
- **WHEN** a client runs `ls /missing` with no writer for its errors
- **THEN** the error carries the program's exit status, names `ls` and ends with its message about the missing path

#### Scenario: Arguments stay out
- **WHEN** a command run with the argument `s3cret` fails without writing anything
- **THEN** the error doesn't contain `s3cret`

### Requirement: A refused command is told apart

A command the server refuses to start, or refuses a session for, as one that allows only tunnels does, SHALL fail with an
exported sentinel. The error SHALL name the program and SHALL NOT hold its arguments.

#### Scenario: A server that allows no commands
- **WHEN** a client runs `deploy` with the argument `s3cret` on a server that refuses to run commands
- **THEN** running it fails with the sentinel, naming `deploy`, and the error doesn't contain `s3cret`

#### Scenario: A server that allows no sessions
- **WHEN** a client runs a command on a server that refuses every session but opens connections
- **THEN** running it fails with the sentinel, and opening a connection through the client works

### Requirement: A command that can't be sent fails alone

A command with a NUL byte in an argument, or whose line is too long for one SSH message to OpenSSH, SHALL fail with an
exported sentinel before anything reaches the server. The error SHALL name the program and SHALL NOT hold its arguments, and
whatever else uses the connection SHALL NOT be affected.

#### Scenario: A NUL byte
- **WHEN** a client runs `echo` with an argument holding a NUL byte while another command runs on it
- **THEN** running it fails with the sentinel, and the other command isn't affected

#### Scenario: A line that's too long
- **WHEN** a client runs `sh` with a script of 300 KiB as an argument
- **THEN** running it fails with the sentinel, and another command runs on the same client

### Requirement: A command ends with its context

When a command's context ends, at any point from opening its session to its exit, running it SHALL ask the remote
program to stop and return an error matching both the context's and its cause, without waiting for the server. The
caller's writers SHALL NOT be written to after running returns, nor SHALL its reader be read from, except by one read
already under way, and the connection SHALL stay usable.

#### Scenario: Cancelled while running
- **WHEN** the context is cancelled while a remote program writes without stopping
- **THEN** running it returns an error matching `context.Canceled`, the writer receives nothing more, and another command
  runs on the same client

#### Scenario: A server that never starts it
- **WHEN** the server never answers the request to run the command, and the context is cancelled
- **THEN** running it returns at once

#### Scenario: Many cancelled commands
- **WHEN** a hundred commands, a few at a time, are cancelled on one client and their programs stop
- **THEN** no session or goroutine is left behind once the server has acknowledged them

### Requirement: Connections open through the server

A client SHALL open TCP connections from the server's side, resolving host names there. Opening one SHALL end with the
caller's context, with an error matching both the context's and its cause.

#### Scenario: A host only the server knows
- **WHEN** a client opens a connection to a name only the server can resolve
- **THEN** the connection reaches it

### Requirement: A tunnelled connection says when it was cut short

A read on a connection opened through a client SHALL end normally only when the other side ended the stream. When the
client was lost or closed first, a read SHALL return what had arrived, then an error matching that sentinel, and so
SHALL a write that fails for the same reason.

#### Scenario: Lost while reading
- **WHEN** the server drops the SSH connection while a caller reads a tunnelled connection to its end
- **THEN** the read returns what arrived, then the lost sentinel

#### Scenario: Closed while reading
- **WHEN** the caller closes the client while reading a tunnelled connection to its end
- **THEN** the read returns what arrived, then the closed sentinel

#### Scenario: Ended by the other side
- **WHEN** the other side sends its data and closes the connection
- **THEN** the read returns all of it and ends normally

### Requirement: An address that can't be sent fails alone

Opening a connection to an address with a NUL byte in its host name, or whose host name is too long to be one, SHALL
fail with the invalid address sentinel before anything reaches the server, and whatever else uses the client SHALL NOT
be affected.

#### Scenario: A NUL byte in the host name
- **WHEN** a client opens a connection to a host name holding a NUL byte while a command runs on it
- **THEN** opening it fails with the sentinel, and the command isn't affected

#### Scenario: A host name that's too long
- **WHEN** a client opens a connection to a host name of 300 KiB
- **THEN** opening it fails with the sentinel, and another connection opens on the same client

### Requirement: The caller can supply the way to the server

A caller SHALL be able to supply the function that opens the connection to the server, such as another client's. The host
key SHALL still be checked against the configured address, and the connect timeout and context SHALL bound the function. A
nil function SHALL leave the client to open the connection itself.

#### Scenario: Through another server
- **WHEN** a client connects to a host through a first client's connections, and the known hosts file lists the host
- **THEN** the connection is made and commands run on the host

#### Scenario: A stalled function
- **WHEN** the supplied function never returns until its context ends
- **THEN** connecting fails once the connect timeout has passed

### Requirement: Records go to the app's logger

The module SHALL log only through the app's logger, and SHALL discard its records when the app has none. Every record
about a client given a name SHALL carry it.

#### Scenario: A named client
- **WHEN** a client named `bastion` loses its connection to a failed keepalive
- **THEN** the warning carries `client=bastion`
