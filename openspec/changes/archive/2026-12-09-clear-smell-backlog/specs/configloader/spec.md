# Spec Delta

## MODIFIED Requirements

### Requirement: An explicit config file must exist

When the caller supplies a config file path, the loader SHALL read that file, with its extension choosing the format, and SHALL fail, naming the path, when the file is missing, unreadable or malformed, or its extension names no supported format, the last matching the unsupported-format error. A file that can't be parsed SHALL fail naming its format and, where the parser reports one, the position, and the error SHALL NOT quote the file's contents.

#### Scenario: Missing file
- **WHEN** the supplied path doesn't exist
- **THEN** the load fails with an error naming the path

#### Scenario: Malformed file
- **WHEN** the supplied file has a syntax error
- **THEN** the load fails with an error naming the path

#### Scenario: Malformed file isn't quoted
- **WHEN** the supplied file has a syntax error on the line holding `password = "hunter2"`
- **THEN** the load fails with an error naming the path, the format and the line, and the error doesn't contain "hunter2"

#### Scenario: Unsupported extension
- **WHEN** the supplied path ends in an extension no supported format uses
- **THEN** the load fails with an error naming the path and matching the unsupported-format error

#### Scenario: A known format without a decoder
- **WHEN** the supplied file is `config.ini`
- **THEN** the load fails with an error matching the unsupported-format error

### Requirement: Values decode by type

Wherever a value comes from, the loader SHALL decode a duration from a string such as `30s`, a slice from a comma-separated string with the spaces around each element trimmed, a byte slice from a string's bytes as they are, and any type that decodes itself from text from its text form. A value that fails to decode SHALL fail the load with an error naming the key and the expected type and matching the undecodable-value error, and SHALL NOT contain the value.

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
- **THEN** the load fails with an error naming `http.port` and an integer type, matching the undecodable-value error, and the error doesn't contain "hunter2"

#### Scenario: Bad text-decoded value
- **WHEN** `trusted` is set to "hunter2"
- **THEN** the load fails with an error naming `trusted`, matching the undecodable-value error, and the error doesn't contain "hunter2"

#### Scenario: Bad duration
- **WHEN** `MY_SVC_HTTP_READ_TIMEOUT` is "soon"
- **THEN** the load fails with an error matching the undecodable-value error, and the error doesn't contain "soon"

## ADDED Requirements

### Requirement: Unloadable config types and defaults fail matchably

A config type that squashes an unexported embedded pointer SHALL fail the load with the module's unexported-embedded error, and a default map entry whose name is empty or holds a dot SHALL fail it with the module's invalid-entry-name error.

#### Scenario: An unexported embedded pointer
- **WHEN** the config type squashes an embedded pointer to an unexported struct
- **THEN** the load fails with an error matching the unexported-embedded error

#### Scenario: A dotted default entry name
- **WHEN** the defaults hold a map entry named `eu.west`
- **THEN** the load fails with an error matching the invalid-entry-name error
