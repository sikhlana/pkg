# redisfaults Specification

## Purpose

Turns Redis error replies and the Redis client's own sentinel errors into faults: a named sentinel per common failure, the shared category saying how to retry, and a message that never repeats the command's arguments.

## Requirements

### Requirement: Common error replies match named sentinels

Translating an error whose chain holds a Redis error reply whose code word exactly equals a mapped code SHALL give a fault that matches that code's sentinel with `errors.Is` and reports the code and its category. The mapped codes are those the module's README lists; an `ERR` reply other than the listed ones, and any other code, SHALL leave the error unchanged.

#### Scenario: A wrong type
- **WHEN** a command fails with a `WRONGTYPE` reply and the error is translated
- **THEN** the fault matches the wrong type sentinel, reports code `WRONGTYPE` and the constraint category

#### Scenario: A replica that's loading
- **WHEN** a command fails with a `LOADING` reply and the error is translated
- **THEN** the fault matches the loading sentinel and its category is transient

#### Scenario: A longer code sharing a prefix
- **WHEN** a RESTORE fails with a `BUSYKEY` reply and the error is translated
- **THEN** the same error is returned, not a busy fault

#### Scenario: Too many clients
- **WHEN** connecting fails with an `ERR max number of clients reached` reply and the error is translated
- **THEN** the fault matches the too many connections sentinel, reports code `ERR` and the capacity category

#### Scenario: A generic error
- **WHEN** a command fails with an `ERR` reply and the error is translated
- **THEN** the same error is returned

### Requirement: The client's nil and transaction failures are faults too

Translating the Redis client's nil reply SHALL give a fault matching the nil sentinel, with code `NIL`, in the missing category. Translating its failed-transaction error, raised when a watched key changed, SHALL give a fault matching the transaction failed sentinel, with code `TXFAILED`, in the contention category.

#### Scenario: A cache miss
- **WHEN** a GET on a missing key returns the nil reply and it is translated
- **THEN** the fault matches the nil sentinel and the client's own nil error

#### Scenario: A watched key changed
- **WHEN** a transaction fails because a watched key changed and the error is translated
- **THEN** the fault matches the transaction failed sentinel and its category is transient

### Requirement: Authentication and permission failures are denied

Translating a failed authentication, a wrong password or a command the user isn't permitted SHALL give a fault matching the access denied sentinel, in the denied category.

#### Scenario: No permission
- **WHEN** a command fails with a `NOPERM` reply and the error is translated
- **THEN** the fault matches the access denied sentinel

### Requirement: The driver error stays reachable

A fault SHALL unwrap to the error it was translated from, so matching the client's own errors still works on the fault.

#### Scenario: Matching the client's sentinel
- **WHEN** a nil reply is translated
- **THEN** matching the fault against the client's own nil error succeeds

### Requirement: A fault's message carries no arguments

A fault's message SHALL hold the sentinel's text and the code, and SHALL NOT include the reply's text, which can repeat the command's keys and values.

#### Scenario: A reply quoting a key
- **WHEN** a command fails with a reply quoting the key `session:42` and the error is translated
- **THEN** the fault's message holds the code and not `session:42`

### Requirement: Translation passes everything else through

Translating nil SHALL give nil, translating an error that holds no Redis error SHALL give the same error, and translating an error that already holds a Redis fault SHALL give the same error.

#### Scenario: Translated twice
- **WHEN** a translated fault is translated again
- **THEN** the same fault is returned

#### Scenario: Another service's error mentioning authentication
- **WHEN** an error that holds no Redis error, with the message `calling billing: unauthenticated`, is translated
- **THEN** the same error is returned

### Requirement: The raw code of any Redis error reply

Reading the code of an error SHALL give the first word of the Redis error reply in its chain when it is shaped like a code (upper-case letters, digits and underscores, starting with a letter), mapped or not, and nothing otherwise, so a reply that starts with data yields no code. The client's nil reply and failed transaction aren't server replies, so they yield none, though their faults report `NIL` and `TXFAILED`.

#### Scenario: An unmapped code
- **WHEN** the code of an error with a `NOTBUSY` reply is read
- **THEN** it is `NOTBUSY`

#### Scenario: The nil reply
- **WHEN** the code of the client's nil reply is read
- **THEN** there is none

#### Scenario: A reply starting with data
- **WHEN** the code of an error reply from a script that starts with `session:42 not found` is read
- **THEN** there is none

### Requirement: Faults add nothing to HTTP problems

Neither a fault nor the driver error in its chain SHALL carry a problem code, status, title, detail, type, instance or extension members, so a fault returned unhandled from an HTTP handler renders as a plain server error with no Redis detail.

#### Scenario: An unhandled fault
- **WHEN** a wrong type fault is checked for each member an HTTP problem writer reads from an error
- **THEN** neither the fault nor the driver error it wraps supplies any of them
