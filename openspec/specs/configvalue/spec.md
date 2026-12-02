# configvalue Specification

## Purpose
Lets a config field take its value from the config itself or from a file, chosen by the operator in the value, and keeps file-backed values current as their files change, without a restart or anything for the module to run.

## Requirements
### Requirement: A value's text is a literal or a file URI

A value field SHALL read text whose scheme is `file` as an RFC 8089 file URI and any other text as a literal. A file URI SHALL have an empty or `localhost` host, an absolute path, and no query or fragment, with percent-encoding decoded; one that breaks these rules SHALL fail the load naming the key. Text with another scheme, or none, SHALL be a literal. Empty text SHALL leave the field unset.

#### Scenario: The full form
- **WHEN** `MY_SVC_DB_PASSWORD` is `file:///run/secrets/db` for a value field `db.password`
- **THEN** the loaded value is backed by `/run/secrets/db`

#### Scenario: The minimal form
- **WHEN** the config file sets a value field to `file:/run/secrets/db`
- **THEN** the loaded value is backed by `/run/secrets/db`

#### Scenario: Localhost
- **WHEN** a value field is set to `file://localhost/run/secrets/db`
- **THEN** the loaded value is backed by `/run/secrets/db`

#### Scenario: Percent-encoding
- **WHEN** a value field is set to `file:///run/my%20secrets/db`
- **THEN** the loaded value is backed by `/run/my secrets/db`

#### Scenario: A host
- **WHEN** a value field is set to `file://etc/secret`
- **THEN** the load fails naming the key

#### Scenario: A relative path
- **WHEN** a value field is set to `file:secrets/db`
- **THEN** the load fails naming the key

#### Scenario: A query
- **WHEN** a value field is set to `file:///run/secrets/db?watch=1`
- **THEN** the load fails naming the key

#### Scenario: A literal
- **WHEN** a value field is set to `hunter2`
- **THEN** the loaded value is the literal `hunter2`

#### Scenario: Another scheme
- **WHEN** a value field is set to `https://example.com/token`
- **THEN** the loaded value is that literal text

#### Scenario: Empty text
- **WHEN** the config file sets a value field to `""`
- **THEN** the loaded field is unset

### Requirement: A file field's text is always a path

A file field SHALL read its text as a path, never as a URI or a literal. A relative path SHALL be resolved against the working directory when the value is opened. Empty text SHALL leave the field unset.

#### Scenario: An absolute path
- **WHEN** `MY_SVC_TLS_CERT_FILE` is `/etc/tls/tls.crt` for a file field `tls.cert_file`
- **THEN** the loaded value is backed by `/etc/tls/tls.crt`

#### Scenario: A relative path
- **WHEN** a file field is set to `certs/tls.crt` and the value is opened in `/srv/app`
- **THEN** the value is read from `/srv/app/certs/tls.crt`

#### Scenario: Text that looks like a URI
- **WHEN** a file field is set to `file:///etc/tls/tls.crt`
- **THEN** the loaded value is backed by a path named `file:///etc/tls/tls.crt`, relative to the working directory

### Requirement: Literals decode by type at load

A literal SHALL decode when the config loads: a string as it is, a byte slice as the string's bytes, an int as a base-10 integer, a float64 as a decimal or exponent form, and a type that decodes itself from text from that text. A literal that fails to decode SHALL fail the load naming the key and the type, and SHALL NOT contain the literal. Setting a value of any other type SHALL fail the load naming the key and the type.

#### Scenario: A text-decoded literal
- **WHEN** a value of `netip.Prefix` is set to `10.0.0.0/8`
- **THEN** the loaded value is that prefix

#### Scenario: Numbers
- **WHEN** an int value is set to `5` and a float64 value to `0.5`, in the config file unquoted or through their env names
- **THEN** the loaded values are 5 and 0.5

#### Scenario: A bad number
- **WHEN** an int value's env name is `hunter2`
- **THEN** the load fails naming the key and the type, and the error doesn't contain "hunter2"

#### Scenario: A bad literal
- **WHEN** a value of `netip.Prefix` is set to `hunter2`
- **THEN** the load fails naming the key and the type, and the error doesn't contain "hunter2"

#### Scenario: An unsupported type
- **WHEN** a config sets a value whose type is a struct that doesn't decode itself from text
- **THEN** the load fails naming the key and the type

### Requirement: Loading reads no files

Loading a config SHALL NOT read, check or open any file a value names, so a value naming a file that doesn't exist SHALL still load. A value no layer sets SHALL load as an unset value.

#### Scenario: A file that doesn't exist
- **WHEN** the config file sets a value field to `file:///missing` and a file field to `/missing`
- **THEN** the config loads, and nothing reports the missing file

#### Scenario: Unset
- **WHEN** neither the config file nor the environment sets a value field
- **THEN** the loaded field is unset

### Requirement: A value never prints its literal

Formatting a value or logging it SHALL show a redaction in place of a literal, and the path for a file-backed value. No error or record SHALL contain a literal.

#### Scenario: A logged literal
- **WHEN** a module logs a value holding the literal `hunter2`
- **THEN** the record doesn't contain "hunter2"

#### Scenario: A logged file value
- **WHEN** a module logs a value backed by `/run/secrets/db`
- **THEN** the record contains `/run/secrets/db`

### Requirement: Opening reads the files and fails naming them

Opening one or more values SHALL read each file-backed one and parse all of their contents together into one value. Every error from opening SHALL name every file path opened and SHALL still match its cause: the underlying file error for a file that can't be read, the module's file-too-large error for a file larger than 1 MiB, the parser's error for contents it rejects, and the module's unset error for an unset value.

#### Scenario: A missing file
- **WHEN** a module opens a value from a certificate file and a key file, and the key file doesn't exist
- **THEN** opening fails with an error naming both paths that matches `fs.ErrNotExist`

#### Scenario: An oversized file
- **WHEN** a module opens a value whose file is larger than 1 MiB
- **THEN** opening fails with an error naming the path that matches the file-too-large error

#### Scenario: Contents that don't parse
- **WHEN** a module opens a value from two files whose contents its parser rejects
- **THEN** opening fails with an error naming both paths that matches the parser's error

#### Scenario: An unset value
- **WHEN** a module opens an unset value
- **THEN** opening fails with an error matching the unset error

#### Scenario: Literals only
- **WHEN** a module opens a certificate and a key given as literals that don't form a pair
- **THEN** opening fails with the parser's error, naming no path and containing neither literal

### Requirement: File contents decode by type

A file-backed value SHALL decode its file's contents by type: a string with trailing `\n` and `\r` characters removed and nothing else changed, a byte slice as the bytes are, and an int, a float64 or a type that decodes itself from text from the contents with trailing `\n` and `\r` removed.

#### Scenario: A string with a trailing newline
- **WHEN** a string value's file holds "s3cret\n"
- **THEN** the opened value is "s3cret"

#### Scenario: Other whitespace
- **WHEN** a string value's file holds " pass word \r\n"
- **THEN** the opened value is " pass word "

#### Scenario: Bytes
- **WHEN** a byte slice value's file ends in "\n"
- **THEN** the opened value keeps the trailing "\n"

### Requirement: An opened value refreshes during use

When an opened value is read and at least the interval has passed since its files were last checked, it SHALL re-read them and, if their contents changed and parse and pass the module's check, SHALL return the new value from that read on. Within the interval it SHALL return the value it has without reading files. The interval SHALL be 30 seconds unless the module opening the value sets another. A literal SHALL never change. Refreshing SHALL need nothing started or stopped.

#### Scenario: A changed file after the interval
- **WHEN** an opened file is replaced with new contents and the value is read 30 seconds after it was opened
- **THEN** the read returns the new contents

#### Scenario: A changed file within the interval
- **WHEN** an opened file is replaced and the value is read 29 seconds after it was opened
- **THEN** the read returns the old contents

#### Scenario: A file replaced through a symlink swap
- **WHEN** the file is reached through a symlink that is swapped to a file with new contents and an unchanged modification time, and the value is read after the interval
- **THEN** the read returns the new contents

#### Scenario: A negative interval
- **WHEN** a module opens a value with a negative interval
- **THEN** opening fails with an error matching the negative-interval error

#### Scenario: A literal
- **WHEN** a value holding a literal is opened and read after the interval
- **THEN** the read returns the literal, and no file is read

#### Scenario: Concurrent reads
- **WHEN** many goroutines read the value while a refresh is due
- **THEN** the files are read at most once for that check, and no read waits for it

### Requirement: A failed refresh keeps the last good value

When a refresh can't read a file, finds one larger than 1 MiB, or finds contents that don't parse or fail the module's check, the value SHALL stay the last good one, and SHALL be checked again once the interval has passed. Contents that failed to parse or pass the check SHALL NOT be parsed again until they change. A module's check SHALL apply to refreshes only, never to opening.

#### Scenario: A file removed
- **WHEN** an opened file is deleted and the value is read after the interval
- **THEN** the read returns the last good value

#### Scenario: Contents rejected by the check
- **WHEN** the module's check rejects the new contents and the value is read after the interval
- **THEN** the read returns the last good value, and once the files hold contents the check accepts, a read after another interval returns those

### Requirement: Several values refresh as one

A value opened from several values SHALL be parsed from all of their contents together, literals included. It SHALL change only when the contents together parse and pass the check, so files rewritten one at a time never produce a value from a mix of old and new contents that fails to parse.

#### Scenario: A certificate written before its key
- **WHEN** a value is opened from a certificate file and a key file, the certificate file is replaced but the key file still holds the old key, and the value is read after the interval
- **THEN** the read returns the old pair, and once the key file is replaced to match, a read after another interval returns the new pair

#### Scenario: A literal beside a file
- **WHEN** a value is opened from a literal certificate and a key file, and the key file is replaced with a key that doesn't match
- **THEN** a read after the interval returns the last good pair

### Requirement: Opening and refreshes are reported through the given logger

A value SHALL be logged at Info when it's opened and when a refresh swaps it in, and a refresh that keeps the last good value SHALL be logged at Warn, each naming the file paths, the attributes the module gives for every record, and any it gives to describe the value. No record SHALL contain any part of a file's contents. Without a logger, a value SHALL refresh the same way and report nothing.

#### Scenario: Opened
- **WHEN** a module opens a file-backed value
- **THEN** one Info record names the file path

#### Scenario: Attributes from the module
- **WHEN** a module opens a value giving the attribute `cert_file` with its path
- **THEN** the Info record carries that attribute

#### Scenario: Swapped in
- **WHEN** a file changes and a read after the interval picks it up
- **THEN** one Info record names the file path and the attributes the module gives for the new value

#### Scenario: No logger
- **WHEN** a value was opened without a logger and its file changes
- **THEN** a read after the interval returns the new contents and nothing panics

### Requirement: A failing refresh is reported once per change

Contents that failed to parse or pass the check SHALL be reported at Warn once, and not again while they stay the same. A file that can't be read SHALL be reported at Warn at every check, since there are no contents to remember.

#### Scenario: Contents that keep failing
- **WHEN** a file is replaced with contents that don't parse, and the value is read across three intervals without the file changing again
- **THEN** exactly one Warn record names the path

#### Scenario: A file that stays missing
- **WHEN** an opened file is deleted and the value is read across three intervals
- **THEN** three Warn records name the path

### Requirement: Errors and records never contain file contents

Errors returned by opening and records written while refreshing SHALL name the file paths involved and SHALL NOT contain any part of a file's contents.

#### Scenario: Contents with a marker
- **WHEN** a file holds bytes that include a recognisable marker string and fails to parse, both when the value is opened and when a refresh reads it
- **THEN** neither the returned error nor the Warn record contains the marker

