# amqpfaults Specification

## Purpose

Turns AMQP 0-9-1 channel and connection exceptions, and messages the broker returns as unroutable, into faults: a named sentinel per common reply code, the shared category saying how to retry, and a message without the broker's reason text.

## Requirements

### Requirement: Common reply codes match named sentinels

Translating an error whose chain holds an AMQP error with a mapped reply code SHALL give a fault that matches that code's sentinel with `errors.Is` and reports the code and its category. The mapped codes are those the module's README lists; the protocol errors and any other code SHALL leave the error unchanged.

#### Scenario: A missing queue
- **WHEN** a passive queue declare fails with reply code 404 and the error is translated
- **THEN** the fault matches the not found sentinel, reports code `404` and the missing category

#### Scenario: A redeclare with different arguments
- **WHEN** a queue declare fails with reply code 406 and the error is translated
- **THEN** the fault matches the precondition failed sentinel and its category isn't transient

#### Scenario: The broker closes the connection
- **WHEN** the connection is closed with reply code 320 and the error is translated
- **THEN** the fault matches the connection forced sentinel and its category is transient

#### Scenario: A protocol error
- **WHEN** an error with reply code 505 is translated
- **THEN** the same error is returned

### Requirement: Using a closed channel is unavailable

Translating the client library's error for a channel or connection that isn't open SHALL give a fault matching the closed sentinel, with code `CLOSED`, in the unavailable category. A server's channel error with the same reply code SHALL NOT match it.

#### Scenario: Publishing on a closed channel
- **WHEN** a publish fails because the channel isn't open and the error is translated
- **THEN** the fault matches the closed sentinel and reports code `CLOSED`

#### Scenario: A server's channel error
- **WHEN** the server closes a channel with reply code 504 and the error is translated
- **THEN** the same error is returned

### Requirement: Returned messages are faults

Translating a message the broker returned SHALL always give a fault: one matching the no route sentinel, in the missing category, for reply code 312, and for any other reply code a fault in the unknown category that matches no sentinel and reports the code.

#### Scenario: An unroutable message
- **WHEN** a mandatory publish is returned with reply code 312 and the return is translated
- **THEN** the fault matches the no route sentinel and reports code `312`

### Requirement: The driver error stays reachable

A fault translated from an error SHALL unwrap to that error, so matching the client library's own error type still works on the fault.

#### Scenario: Reading the reason
- **WHEN** a 404 error is translated
- **THEN** the library's AMQP error, with its reason, can still be taken from the fault's chain

### Requirement: A fault's message carries no reason text

A fault's message SHALL hold the sentinel's text, or the category's name for an unmapped return, and the reply code, and SHALL NOT include the broker's reason text, which names queues, exchanges and virtual hosts.

#### Scenario: A missing queue's reason
- **WHEN** an error whose reason names the queue `orders` is translated
- **THEN** the fault's message holds reply code 404 and not `orders`

### Requirement: Translation passes everything else through

Translating nil SHALL give nil, translating an error that holds no AMQP error SHALL give the same error, and translating an error that already holds an AMQP fault SHALL give the same error.

#### Scenario: Translated twice
- **WHEN** a translated fault is translated again
- **THEN** the same fault is returned

### Requirement: The raw code of any AMQP error

Reading the code of an error SHALL give the reply code of the AMQP error in its chain, mapped or not, or nothing when the chain holds none.

#### Scenario: A protocol error's code
- **WHEN** the code of an error with reply code 505 is read
- **THEN** it is `505`

### Requirement: Faults add nothing to HTTP problems

Neither a fault nor the driver error in its chain SHALL carry a problem code, status, title, detail, type, instance or extension members, so a fault returned unhandled from an HTTP handler renders as a plain server error with no broker detail.

#### Scenario: An unhandled fault
- **WHEN** a not found fault is checked for each member an HTTP problem writer reads from an error
- **THEN** neither the fault nor the driver error it wraps supplies any of them
