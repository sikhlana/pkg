# Spec Delta

## MODIFIED Requirements

### Requirement: Only known env names are read

The loader SHALL read no environment variable other than the env names of known keys. A variable named after a section SHALL NOT affect the keys beneath it, and a known key's env name followed by `_FILE` SHALL NOT affect that key.

#### Scenario: Section-named variable
- **WHEN** the file sets `http.port` to 9090 and `MY_SVC_HTTP` is set
- **THEN** the loaded `http.port` is 9090

#### Scenario: Unknown prefixed variable
- **WHEN** `MY_SVC_HTTP_PROT` is set and no key has that env name
- **THEN** the load is unaffected

#### Scenario: A file variable beside a plain key
- **WHEN** the config declares `db.password` and no `db.password_file`, the file sets `db.password`, and `MY_SVC_DB_PASSWORD_FILE` names a file
- **THEN** the loaded `db.password` is the file's value, and the named file isn't read

### Requirement: Env names never collide

When two keys would share an env name, the load SHALL fail with an error naming both keys. This SHALL apply to map entries from the file and the defaults as well as to struct leaves.

#### Scenario: Underscore ambiguity
- **WHEN** the config declares both `http.read_timeout` and `http_read.timeout`
- **THEN** the load fails naming both keys

#### Scenario: Map entries that normalise alike
- **WHEN** the file defines map entries `tenants.acme-corp` and `tenants.acme_corp` that both have a `url`
- **THEN** the load fails naming both keys

#### Scenario: Key beside its file twin
- **WHEN** the config declares both `tls.key` and `tls.key_file`
- **THEN** the load succeeds, and each key is set through its own env name

### Requirement: Values decode by type

Wherever a value comes from, the loader SHALL decode a duration from a string such as `30s`, a slice from a comma-separated string with the spaces around each element trimmed, a byte slice from a string's bytes as they are, and any type that decodes itself from text from its text form. A value that fails to decode SHALL fail the load with an error naming the key and the expected type, and SHALL NOT contain the value.

#### Scenario: Duration
- **WHEN** `MY_SVC_HTTP_READ_TIMEOUT` is `30s`
- **THEN** the loaded read timeout is 30 seconds

#### Scenario: Comma-separated slice
- **WHEN** `MY_SVC_HOSTS` is `a,b`
- **THEN** the loaded `hosts` holds a and b

#### Scenario: Spaces after commas
- **WHEN** `MY_SVC_HOSTS` is `a, b`
- **THEN** the loaded `hosts` holds a and b, without a leading space

#### Scenario: Byte slice from a secret file
- **WHEN** `MY_SVC_KEY` holds `abc,def` for a `[]byte` field, as a secret a platform injects from a file would
- **THEN** the loaded key is those seven bytes, unsplit

#### Scenario: Text-decoded types
- **WHEN** the file sets `log.level` to `debug` for a `slog.Level` field and `trusted` to `10.0.0.0/8` for a `netip.Prefix` field
- **THEN** both decode to those values

#### Scenario: Bad number
- **WHEN** `MY_SVC_HTTP_PORT` is "hunter2"
- **THEN** the load fails with an error naming `http.port` and an integer type, and the error doesn't contain "hunter2"

#### Scenario: Bad text-decoded value
- **WHEN** `trusted` is set to "hunter2"
- **THEN** the load fails with an error naming `trusted`, and the error doesn't contain "hunter2"

### Requirement: Loading has no side effects

A load SHALL NOT modify the process environment or any state shared with other loads, and the loaded config SHALL share no map, slice or pointer with the caller's defaults. Loads with different names or config types in one process SHALL NOT affect each other.

#### Scenario: Secret stays out of the environment
- **WHEN** a load sets `db.password` from the config file
- **THEN** `MY_SVC_DB_PASSWORD` is still unset in the process environment afterwards

#### Scenario: Loaded config doesn't alias the defaults
- **WHEN** a load's result has a slice or map from the defaults changed, and the same options are loaded again
- **THEN** the second load returns the defaults unchanged

#### Scenario: Independent loads
- **WHEN** a process loads two config types under two names
- **THEN** each load sees only its own defaults, file and env names

### Requirement: Loading is reported through the caller's logger

The loader SHALL report through the logger it's given, or under fx through the app's logger when the app provides one. It SHALL report at Info which config file it read, or that the search found none, naming the directories it searched. It SHALL report at Debug each key set from its env variable, naming the key and the variable. It SHALL report at Warn each unknown file key it ignores because unknown keys are allowed, naming the key. No record SHALL contain a config value. Failures SHALL be returned, not logged. Without a logger, the loader SHALL load the same way and report nothing.

#### Scenario: File read
- **WHEN** the search finds a config file
- **THEN** an Info record names that file's path

#### Scenario: No file found
- **WHEN** the search finds no config file
- **THEN** an Info record says so and names each place searched

#### Scenario: Key from the environment
- **WHEN** `MY_SVC_HTTP_PORT` sets `http.port` to 9191
- **THEN** a Debug record names `http.port` and `MY_SVC_HTTP_PORT`, and no record contains 9191

#### Scenario: Key from a secret file
- **WHEN** the config declares a plain `db.password` and `MY_SVC_DB_PASSWORD_FILE` names a file
- **THEN** no record names that variable or the file's path, since neither is read

#### Scenario: Ignored unknown key
- **WHEN** unknown keys are allowed and the file sets `htpp.port`
- **THEN** a Warn record names `htpp.port`

#### Scenario: Failure is returned, not logged
- **WHEN** the loaded `http.port` fails its `min=1024` rule
- **THEN** the violation is in the returned error, and no record mentions it

#### Scenario: No logger
- **WHEN** the caller gives no logger
- **THEN** the load behaves the same and writes nothing

#### Scenario: The fx app's logger
- **WHEN** an fx app provides a `*slog.Logger` and loads its config through the loader's provider
- **THEN** the loader reports through that logger

## ADDED Requirements

### Requirement: Numbers in the file reach text-decoded structs as text

A number or boolean in the config file headed for a struct type that decodes itself from text SHALL decode from its text form, as the same text would from the environment. A field of a numeric kind SHALL keep taking the number as it is.

#### Scenario: An unquoted number for a text-decoded struct
- **WHEN** the file sets `limit` to an unquoted 5 for a field of a struct type that decodes itself from text
- **THEN** the field decodes from the text `5`

#### Scenario: A number for a numeric text-decoded type
- **WHEN** the file sets `log.level` to 4 for a `slog.Level` field
- **THEN** the loaded level is `slog.LevelWarn`

## REMOVED Requirements

### Requirement: Secrets can come from files

**Reason**: Reading every key's `<ENV>_FILE` once at load can't keep a rotating secret current, and it made `x` beside `x_file` a collision. A field now takes a value from a file only when its type is a configvalue type, which reads the source from the value itself and is opened and kept current by the module that uses it.

**Migration**: Give the field a configvalue type and set its value to a `file:` URI, such as `MY_SVC_DB_PASSWORD=file:///run/secrets/db`. A module that wants to keep an existing `*_file` key working declares it as a configvalue file field, whose value is a plain path. The module opens the value and reads it where it uses it, and gets rotation too.
