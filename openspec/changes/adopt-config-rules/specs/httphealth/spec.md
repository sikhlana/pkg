## MODIFIED Requirements

### Requirement: Checks are added by name

Under fx, an app SHALL add a check under a name from a constructor that may take dependencies from the graph. A constructor returning no check SHALL leave it out. A check's constructor SHALL run, and its dependencies be built, only in a command that serves the probes. A name used twice SHALL fail startup with an error naming it, and a name that's empty or holds anything but lowercase letters, digits, `-` and `_` SHALL fail startup with the module's invalid-name error.

#### Scenario: A check from a dependency
- **WHEN** an app adds check `db` from a constructor that takes the app's database client and returns its ping
- **THEN** `/readyz` runs the ping under the name `db`

#### Scenario: No check returned
- **WHEN** a check's constructor returns no check
- **THEN** `/readyz` doesn't list it, and answers 200 when the other checks pass

#### Scenario: No check built where the probes aren't served
- **WHEN** a command lists the module with a check whose constructor takes a dependency, and neither runs the health server nor mounts the probes
- **THEN** the check's constructor doesn't run and its dependency isn't built

#### Scenario: A repeated name
- **WHEN** two checks are added under the name `db`
- **THEN** startup fails with an error naming `db`

#### Scenario: An invalid name
- **WHEN** a check is added under the name `db:primary`
- **THEN** startup fails with an error matching the invalid-name error

#### Scenario: A name with a capital or a dot
- **WHEN** a check is added under the name `DB` or `db.primary`
- **THEN** startup fails with an error matching the invalid-name error, naming the name

### Requirement: The health server is the module's own

The health server SHALL take its listen settings from the module's config, which holds httpserver's operator keys, validated as httpserver validates a server's config and reported under that config's key. It SHALL serve with httpserver's default developer settings, which nothing in the module changes. It SHALL be built without the app's httpserver Provider, so a decoration of that Provider SHALL NOT apply to it. Its records SHALL carry the server name `httphealth`.

#### Scenario: Settings from the module's config
- **WHEN** the module's config sets host `127.0.0.1` and port 9090
- **THEN** the health server listens on 127.0.0.1:9090

#### Scenario: httpserver's default settings
- **WHEN** the module's config sets only a port
- **THEN** the health server serves with httpserver's default read, read header, write and idle timeouts

#### Scenario: No developer keys in the config
- **WHEN** the module's config section sets `read_timeout` or `write_timeout`
- **THEN** loading the config fails naming the key as unknown

#### Scenario: An invalid config
- **WHEN** the module's config sets port 70000
- **THEN** validating it reports the port under the config's key

#### Scenario: App-wide decorations don't reach it
- **WHEN** an app decorates the httpserver Provider to wrap every server's handler
- **THEN** requests to the health server don't pass through the wrap
