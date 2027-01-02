# dialer Specification Delta

## REMOVED Requirements

### Requirement: Each entry's backend resolves among those listed

**Reason**: The key is called what it picks.

**Migration**: Rename `mode` to `backend` in each dialers entry. What picking promises is under "Each entry picks a listed backend".

### Requirement: Only the section in use is checked

**Reason**: The key is called what it picks.

**Migration**: None beyond renaming `mode`. The same promises are under "Only the picked backend's section is checked".

## MODIFIED Requirements

### Requirement: The operator defines the dialers

Each entry under the app's dialers section SHALL define a dialer under its key, with no code declaring the name. A name SHALL
hold only lowercase letters, digits, `-` and `_`; any other SHALL fail startup with `ErrInvalidName`, naming it. An app that
lists dialer's Module and has no entry SHALL start.

#### Scenario: Two dialers over one backend

- **GIVEN** the entries private and partner, both with `backend: ssh` and each naming its own server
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
- **WHEN** an entry's `backend` is `native`
- **THEN** startup fails with `ErrUndeclared`, naming ssh as the only backend listed

#### Scenario: A backend registered twice fails startup

- **WHEN** two backends are registered under the name ssh
- **THEN** startup fails with `ErrDuplicateBackend`, naming ssh

### Requirement: An app can bring a backend of its own

An app SHALL be able to register a backend under a name of its choice, which an entry's `backend` then picks as it does ours. The
backend SHALL be built once for each dialer in use, from the dialer's name and the section its entry holds under the backend's
name.

#### Scenario: A backend dialer doesn't know

- **GIVEN** an app that registers a wireguard backend and whose dialers section has a `wireguard` section
- **WHEN** a client uses the entry home, whose `backend` is `wireguard`
- **THEN** the backend is built with the name home and that entry's `wireguard` section, and the client connects through it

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
- **WHEN** a client uses an entry whose `backend` is `native`
- **THEN** it connects

## ADDED Requirements

### Requirement: Each entry picks a listed backend

Every entry SHALL resolve its `backend` at startup, whether or not anything uses it: unset, the only backend listed; with several,
it's required, and startup fails with `ErrChoiceRequired`; naming none of them, with `ErrUndeclared`; with none listed, with
`ErrNothingDeclared`. Each error SHALL name the key, `dialers.<name>.backend`, and the backends.

#### Scenario: The only backend

- **GIVEN** an app that lists only the ssh backend
- **WHEN** an entry sets no `backend`
- **THEN** its connections go through SSH

#### Scenario: Several backends and none picked

- **GIVEN** an app that lists the native and ssh backends
- **WHEN** the entry private sets no `backend`
- **THEN** startup fails with `ErrChoiceRequired`, naming `dialers.private.backend`, native and ssh

#### Scenario: A mistyped backend nobody uses

- **WHEN** an entry no client uses sets `backend: shh`
- **THEN** startup fails with `ErrUndeclared`, naming its `backend` key and the backends listed

### Requirement: Only the picked backend's section is checked

An entry MAY hold a section for each backend the app's config names, under the backend's name. Only the section of the backend
it resolves to SHALL be checked, once something asks for the dialer, and a problem there SHALL fail whatever asked, naming the
key. So environments can differ by `backend` alone.

#### Scenario: Environments differ by backend alone

- **GIVEN** two configs alike but for the entry private's `backend`, `ssh` in one and `native` in the other, each with the same
  `ssh` section
- **WHEN** the app starts on each and a client uses private
- **THEN** the first connects through the SSH server and the second directly

#### Scenario: An incomplete section in use

- **GIVEN** the entry private with `backend: ssh` and an `ssh` section with no user
- **WHEN** a client that uses private is built
- **THEN** the build fails, naming `dialers.private.ssh.user`

#### Scenario: An incomplete section nobody uses

- **GIVEN** the same entry, which no client names
- **WHEN** the app starts
- **THEN** startup succeeds
