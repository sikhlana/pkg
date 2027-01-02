# dialer Specification

## Purpose

Gives an app's clients named ways out of the process, which its operator defines: directly, through an SSH server, through a
SOCKS5 proxy, or by a means the app brings itself.

## Requirements

### Requirement: The operator defines the dialers

Each entry under the app's dialers section SHALL define a dialer under its key, with no code declaring the name. A name SHALL
hold only lowercase letters, digits, `-` and `_`; any other SHALL fail startup with `ErrInvalidName`, naming it. An app that
lists dialer's Module and has no entry SHALL start.

#### Scenario: Two dialers over one backend

- **GIVEN** the entries private and partner, both with `mode: ssh` and each naming its own server
- **WHEN** one client uses private and another partner
- **THEN** each one's connections go through its own dialer's server

#### Scenario: A name with a capital fails startup

- **WHEN** the dialers section holds an entry under `Private`, as a config built in code can
- **THEN** startup fails with `ErrInvalidName`, naming `Private`

### Requirement: Backends are listed by the developer

dialer SHALL register no backend of its own accord, its own native one included: an app has those it lists. A name registered
twice SHALL fail startup with `ErrDuplicateBackend`.

#### Scenario: Native is there only when listed

- **GIVEN** an app that lists only the ssh backend
- **WHEN** an entry's `mode` is `native`
- **THEN** startup fails with `ErrUndeclared`, naming ssh as the only backend listed

#### Scenario: A backend registered twice fails startup

- **WHEN** two backends are registered under the name ssh
- **THEN** startup fails with `ErrDuplicateBackend`, naming ssh

### Requirement: An app can bring a backend of its own

An app SHALL be able to register a backend under a name of its choice, which an entry's `mode` then picks as it does ours. The
backend SHALL be built once for each dialer in use, from the dialer's name and the section its entry holds under the backend's
name.

#### Scenario: A backend dialer doesn't know

- **GIVEN** an app that registers a wireguard backend and whose dialers section has a `wireguard` section
- **WHEN** a client uses the entry home, whose `mode` is `wireguard`
- **THEN** the backend is built with the name home and that entry's `wireguard` section, and the client connects through it

### Requirement: Each entry's backend resolves among those listed

Every entry SHALL resolve its `mode` at startup, whether or not anything uses it: unset, the only backend listed; with several,
it's required, and startup fails with `ErrChoiceRequired`; naming none of them, with `ErrUndeclared`; with none listed, with
`ErrNothingDeclared`. Each error SHALL name the key, `dialers.<name>.mode`, and the backends.

#### Scenario: The only backend

- **GIVEN** an app that lists only the ssh backend
- **WHEN** an entry sets no `mode`
- **THEN** its connections go through SSH

#### Scenario: Several backends and no mode

- **GIVEN** an app that lists the native and ssh backends
- **WHEN** the entry private sets no `mode`
- **THEN** startup fails with `ErrChoiceRequired`, naming `dialers.private.mode`, native and ssh

#### Scenario: A mistyped mode nobody uses

- **WHEN** an entry no client uses sets `mode: shh`
- **THEN** startup fails with `ErrUndeclared`, naming its `mode` key and the backends listed

### Requirement: Only the section in use is checked

An entry MAY hold a section for each backend the app's config names, under the backend's name. Only the section of the backend
it resolves to SHALL be checked, once something asks for the dialer, and a problem there SHALL fail whatever asked, naming the
key. So environments can differ by `mode` alone.

#### Scenario: Environments differ by mode alone

- **GIVEN** two configs alike but for the entry private's `mode`, `ssh` in one and `native` in the other, each with the same
  `ssh` section
- **WHEN** the app starts on each and a client uses private
- **THEN** the first connects through the SSH server and the second directly

#### Scenario: An incomplete section in use

- **GIVEN** the entry private with `mode: ssh` and an `ssh` section with no user
- **WHEN** a client that uses private is built
- **THEN** the build fails, naming `dialers.private.ssh.user`

#### Scenario: An incomplete section nobody uses

- **GIVEN** the same entry, which no client names
- **WHEN** the app starts
- **THEN** startup succeeds

### Requirement: The app's sections match the registered backends

Each backend section the app's config names SHALL be keyed by a registered backend's name and typed as that backend's section.
One that names no registered backend SHALL fail startup with `ErrUndeclared`, and one of another type with `ErrInvalidBuild`.
A registered backend the config names no section for SHALL be built from a zero section.

#### Scenario: A section for no registered backend

- **GIVEN** an app whose config names an `ssh` section and which doesn't list the ssh backend
- **WHEN** the app starts
- **THEN** startup fails with `ErrUndeclared`, naming the field and the registered backends

#### Scenario: A backend with no section

- **GIVEN** an app that lists the native backend and whose config names no section for it
- **WHEN** a client uses an entry whose `mode` is `native`
- **THEN** it connects

### Requirement: An unknown dialer is never a direct connection

Asking for a dialer no entry defines SHALL fail with `ErrUnknownDialer`, naming it and the dialers there are. So SHALL asking
for one in an app that doesn't list dialer's Module.

#### Scenario: A mistyped dialer

- **GIVEN** the entries partner and private
- **WHEN** a client's `dialer` is `privat`
- **THEN** its build fails with `ErrUnknownDialer`, naming `privat`, partner and private, and nothing is dialled

#### Scenario: No dialers in the app

- **GIVEN** an app that doesn't list dialer's Module
- **WHEN** a client's `dialer` is `private`
- **THEN** its build fails with `ErrUnknownDialer`, naming `private`

### Requirement: A dialer connects when it's first needed

Building the app and asking for a dialer SHALL open nothing. A dial SHALL make whatever connection the dialer needs, before the
app has started too, since some clients connect as they're built.

#### Scenario: A dial while the app is being built

- **GIVEN** a client that connects in its constructor
- **WHEN** the app is built, and hasn't started
- **THEN** the client connects through its dialer

#### Scenario: A dialer nobody uses

- **WHEN** an app with an entry no client names starts
- **THEN** nothing connects to that entry's server

### Requirement: A dialer in use is proved at startup

Every dialer asked for while the app is built SHALL be proved to work when the app starts, before the start hooks of the
clients that asked. One that doesn't work SHALL fail startup, naming it, and those that connected SHALL be closed.

#### Scenario: A bastion that's down

- **GIVEN** an HTTP client, which itself checks nothing at startup, using a dialer whose SSH server is down
- **WHEN** the app starts
- **THEN** startup fails, naming the dialer and why it couldn't connect

### Requirement: Dialers close after their clients

Every dialer SHALL close once when the app stops, after the stop hooks of the clients that asked for it. A dial after that
SHALL fail with `ErrClosed`.

#### Scenario: A client that finishes its work on stop

- **GIVEN** a client whose stop hook sends its server a request through a dialer and waits for the answer
- **WHEN** the app stops
- **THEN** it gets the answer, and the dialer closes afterwards

#### Scenario: A dial after the app has stopped

- **WHEN** something dials through a dialer of an app that has stopped
- **THEN** it fails with `ErrClosed`

### Requirement: A failed dial says which way it went

The error of a failed dial SHALL name the dialer, and SHALL match both the backend's own error and, when the caller's context
has ended, the context's. It SHALL be the `*net.OpError` a failed direct dial gives, a timeout when the backend's was one, so
clients retry it alike. It SHALL return as soon as that context ends.

#### Scenario: A refused connection

- **WHEN** a dial through private reaches a server that refuses it
- **THEN** its error names private and the address, and is a `*net.OpError` whose operation is `dial`

#### Scenario: A context that ends

- **WHEN** a dial's context is cancelled while the dialer waits for its server
- **THEN** the dial returns at once with an error matching `context.Canceled`

### Requirement: A dialled connection behaves as a direct one

A connection from any of our backends SHALL honour read and write deadlines, allow reads, writes and closing at once, and end a
waiting read or write when it's closed. Its remote address SHALL be one that, dialled through the same dialer, reaches the same
server.

#### Scenario: A read past its deadline

- **WHEN** a read waits on a dialled connection whose read deadline passes
- **THEN** it returns a timeout, and a later read with a later deadline gets what then arrives

#### Scenario: Closing under a waiting read

- **WHEN** a dialled connection is closed while a read waits on it
- **THEN** the read returns at once

#### Scenario: A second connection to the same server

- **GIVEN** a connection to `db.internal:5432` through a dialer whose far side alone resolves the name
- **WHEN** something dials that connection's remote address through the same dialer
- **THEN** it reaches the same server

### Requirement: Dialers can be built by hand

An app without fx SHALL be able to build its dialers from names and backends, with the same rules for names, unknown dialers,
startup and closing.

#### Scenario: Without fx

- **WHEN** dialers are built by hand over one backend named private, and a client asks for private
- **THEN** it connects through that backend
