# mysqlfaults Specification

## Purpose

Turns MySQL errors into faults: a named sentinel per common error number, the shared category saying how to retry, and a message that never repeats the failed call's values.

## Requirements

### Requirement: Common error numbers match named sentinels

Translating an error whose chain holds a MySQL error with a mapped error number SHALL give a fault that matches that number's sentinel with `errors.Is` and reports the number and its category. The mapped numbers are those the module's README lists; any other number SHALL leave the error unchanged.

#### Scenario: A duplicate entry
- **WHEN** an insert fails with error 1062 and the error is translated
- **THEN** the fault matches the unique violation sentinel, reports code `1062` and the constraint category

#### Scenario: Both foreign key failures
- **WHEN** an insert fails with error 1452, or a delete with error 1451, and the error is translated
- **THEN** either fault matches the foreign key violation sentinel

#### Scenario: A lock wait timeout
- **WHEN** a statement fails with error 1205 and the error is translated
- **THEN** the fault matches the shared lock not available sentinel, reports code `1205` and its category is transient

#### Scenario: An unmapped number
- **WHEN** an error with number 1064 is translated
- **THEN** the same error is returned

### Requirement: No rows is a missing fault

Translating an error whose chain holds the standard library's no-rows error SHALL give a fault matching the shared no rows sentinel, with code `NO_ROWS`, in the missing category, that still matches the no-rows error itself.

#### Scenario: A lookup that finds nothing
- **WHEN** a query that finds no rows returns `sql.ErrNoRows` and it is translated
- **THEN** the fault matches the shared no rows sentinel and `sql.ErrNoRows`, reports code `NO_ROWS` and the missing category

### Requirement: The driver error stays reachable

A fault SHALL unwrap to the error it was translated from, so matching the driver's own error type or another sentinel in the original chain still works on the fault.

#### Scenario: Reading the driver error
- **WHEN** a duplicate entry is translated
- **THEN** the driver's MySQL error, with its full message, can still be taken from the fault's chain

### Requirement: A fault's message carries no values

A fault's message SHALL hold the sentinel's text and the error number, and SHALL NOT include the driver's message or any value from the failed call.

#### Scenario: A duplicate email
- **WHEN** an insert fails with error 1062 and a message quoting the duplicate address, and the error is translated
- **THEN** the fault's message names the unique violation and error 1062, and not the address

### Requirement: Translation passes everything else through

Translating nil SHALL give nil, translating an error that holds neither a MySQL error nor the standard library's no-rows error SHALL give the same error, and translating an error that already holds a MySQL fault SHALL give the same error.

#### Scenario: Translated twice
- **WHEN** a translated fault is translated again
- **THEN** the same fault is returned

#### Scenario: A driver error without a number
- **WHEN** the driver's invalid connection error is translated
- **THEN** the same error is returned

### Requirement: The raw code of any MySQL error

Reading the code of an error SHALL give the error number of the MySQL error in its chain, mapped or not, or nothing when the chain holds none.

#### Scenario: An unmapped number
- **WHEN** the code of an error with number 1064 is read
- **THEN** it is `1064`

### Requirement: Faults add nothing to HTTP problems

Neither a fault nor the driver error in its chain SHALL carry a problem code, status, title, detail, type, instance or extension members, so a fault returned unhandled from an HTTP handler renders as a plain server error with no database detail.

#### Scenario: An unhandled fault
- **WHEN** a duplicate entry fault is checked for each member an HTTP problem writer reads from an error
- **THEN** neither the fault nor the driver error it wraps supplies any of them
