# postgresfaults Specification

## Purpose

Turns Postgres errors into faults: a named sentinel per common SQLSTATE, the shared category saying how to retry, and a message that never repeats the failed call's values.

## Requirements

### Requirement: Common SQLSTATEs match named sentinels

Translating an error whose chain holds a Postgres error with a mapped SQLSTATE SHALL give a fault that matches that code's sentinel with `errors.Is` and reports the code and its category. The mapped codes are those the module's README lists: integrity, data, rollback, lock, cancellation, shutdown, starting, read-only, connection limit, undefined object and privilege failures.

#### Scenario: A duplicate key
- **WHEN** an insert fails with SQLSTATE 23505 and the error is translated
- **THEN** the fault matches the unique violation sentinel, reports code `23505` and the constraint category

#### Scenario: A server starting up
- **WHEN** connecting fails with SQLSTATE 57P03 and the error is translated
- **THEN** the fault matches the starting sentinel and its category is unavailable

#### Scenario: A deadlock
- **WHEN** a transaction fails with SQLSTATE 40P01 and the error is translated
- **THEN** the fault matches the deadlock sentinel and its category is transient

### Requirement: Unmapped codes in a known class keep the class's category

Translating a Postgres error with an unmapped SQLSTATE in class 08 (except 08007 and 08P01), 22, 23, 28 or 53 (except 53400) SHALL give a fault in that class's category (unavailable, input, constraint, denied, capacity) that matches no code sentinel. Any other unmapped SQLSTATE, class 40's included, SHALL leave the error unchanged.

#### Scenario: An unmapped integrity code
- **WHEN** an error with SQLSTATE 23000 is translated
- **THEN** the fault is in the constraint category and matches no code sentinel

#### Scenario: Statement completion unknown
- **WHEN** an error with SQLSTATE 40003 is translated
- **THEN** the same error is returned, since the statement may have committed

#### Scenario: Transaction resolution unknown
- **WHEN** an error with SQLSTATE 08007 is translated
- **THEN** the same error is returned, since the transaction may have committed

#### Scenario: A code outside the known classes
- **WHEN** an error with SQLSTATE 42601 is translated
- **THEN** the same error is returned

### Requirement: No rows is a missing fault

Translating an error whose chain holds the standard library's no-rows error SHALL give a fault matching the shared no rows sentinel, with code `NO_ROWS`, in the missing category, that still matches the no-rows error itself.

#### Scenario: A lookup that finds nothing
- **WHEN** a pgx query that finds no rows returns its no-rows error and it is translated
- **THEN** the fault matches the shared no rows sentinel and `sql.ErrNoRows`, reports code `NO_ROWS` and the missing category

### Requirement: The driver error stays reachable

A fault SHALL unwrap to the error it was translated from, so matching the driver's own error type or another sentinel in the original chain still works on the fault.

#### Scenario: Reading the driver error
- **WHEN** a unique violation is translated
- **THEN** the driver's Postgres error, with its full detail, can still be taken from the fault's chain

### Requirement: A fault's message carries no values

A fault's message SHALL hold the sentinel's text, or the category's name for a class-only fault, the SQLSTATE, and the constraint's name when Postgres reports one, and SHALL NOT include the driver's message or any value from the failed call.

#### Scenario: A duplicate email
- **WHEN** an insert fails on constraint `users_email_key` with a message quoting the duplicate address, and the error is translated
- **THEN** the fault's message names the unique violation, SQLSTATE 23505 and `users_email_key`, and not the address

### Requirement: The constraint name is exposed

A fault SHALL report the name of the constraint Postgres reported, or none when it reported none.

#### Scenario: A foreign key
- **WHEN** a delete fails with SQLSTATE 23503 on constraint `orders_user_id_fkey` and the error is translated
- **THEN** the fault reports constraint `orders_user_id_fkey`

### Requirement: Translation passes everything else through

Translating nil SHALL give nil, translating an error that holds neither a Postgres error nor the standard library's no-rows error SHALL give the same error, and translating an error that already holds a Postgres fault SHALL give the same error.

#### Scenario: Translated twice
- **WHEN** a translated fault is translated again
- **THEN** the same fault is returned

#### Scenario: A context error
- **WHEN** a context cancellation error is translated
- **THEN** the same error is returned

### Requirement: The raw code of any Postgres error

Reading the code of an error SHALL give the SQLSTATE of the Postgres error in its chain, mapped or not, or nothing when the chain holds none.

#### Scenario: An unmapped code
- **WHEN** the code of an error with SQLSTATE 42601 is read
- **THEN** it is `42601`

### Requirement: Faults add nothing to HTTP problems

Neither a fault nor the driver error in its chain SHALL carry a problem code, status, title, detail, type, instance or extension members, so a fault returned unhandled from an HTTP handler renders as a plain server error with no database detail.

#### Scenario: An unhandled fault
- **WHEN** a unique violation fault is checked for each member an HTTP problem writer reads from an error
- **THEN** neither the fault nor the driver error it wraps supplies any of them
