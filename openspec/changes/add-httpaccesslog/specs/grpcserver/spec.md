# Spec Delta

## ADDED Requirements

### Requirement: A call's outcome is reported to the request's record

When a request's context carries httpserver's request record, a call that reaches the server's interceptors SHALL report
its procedure, without the leading slash, the code the client receives by its gRPC name, and that code's HTTP equivalent
as the Connect protocol defines it, whichever protocol carried the call and whether or not the server is instrumented. A
call refused before them SHALL report nothing.

#### Scenario: A failed gRPC call
- **WHEN** a gRPC client's call to `/acme.v1.SitesService/Get` fails with `NotFound`, on a server with no telemetry
- **THEN** the record holds `acme.v1.SitesService/Get`, `NOT_FOUND` and 404

#### Scenario: The code after the built-in interceptors
- **WHEN** a handler panics, or a stream is ended by the server's shutdown
- **THEN** the record holds `INTERNAL` and 500, or `UNAVAILABLE` and 503, as the client got

#### Scenario: A refusal by an app's interceptor
- **WHEN** an interceptor the app added refuses a call with `Unauthenticated`
- **THEN** the record holds the procedure, `UNAUTHENTICATED` and 401

#### Scenario: A call refused before the interceptors
- **WHEN** a gRPC call arrives with a deadline that has already passed
- **THEN** the record holds no RPC

#### Scenario: Every code matches Connect's
- **WHEN** a Connect client's unary call fails with each of the codes in turn
- **THEN** the HTTP equivalent reported is the HTTP status that call was answered with

### Requirement: An unknown method is reported without its name

A call to a method a served service doesn't have SHALL report `_OTHER` as its procedure, and SHALL NOT report the name
the client sent.

#### Scenario: A made-up method
- **WHEN** a client calls `/acme.v1.SitesService/Whatever123`
- **THEN** the record holds `_OTHER`, `UNIMPLEMENTED` and 501
