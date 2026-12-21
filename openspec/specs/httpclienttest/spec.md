# httpclienttest Specification

## Purpose

Fakes the outgoing side of an app's HTTP clients in tests: requests answered by pattern through the app's own codecs, every request recorded, and any request nobody stubbed failing the test, so client code is tested without the network.

## Requirements

### Requirement: Requests are answered by the most specific matching pattern

A fake SHALL answer each request with the answer registered under the most specific pattern matching its method, host and path, in net/http ServeMux pattern syntax. The host SHALL be the one the request goes on the wire with, without its port, and an empty path SHALL match as "/", as it goes on the wire. A pattern without a method SHALL match every method, and one without a host every host. Path wildcards SHALL be readable by an answer chosen from the request.

#### Scenario: More specific pattern wins

- **GIVEN** answers under `api.test/users/` and `GET api.test/users/{id}`
- **WHEN** the client sends `GET https://api.test/users/42`
- **THEN** it gets the answer registered under `GET api.test/users/{id}`

#### Scenario: Wildcard read by a chosen answer

- **GIVEN** an answer chosen from the request under `GET api.test/users/{id}`
- **WHEN** the client sends `GET https://api.test/users/42`
- **THEN** the answer sees `42` as the `id` wildcard

#### Scenario: Chosen answer reads the body

- **GIVEN** an answer chosen from the request under `POST api.test/orders`
- **WHEN** the client sends a POST with a body
- **THEN** the chosen answer reads the whole body

#### Scenario: Host override and port

- **GIVEN** an answer under `GET api.test/users/{id}`
- **WHEN** the client sends `GET https://10.0.0.1:8443/users/42` with its Host set to `api.test:8443`
- **THEN** that pattern answers it

#### Scenario: HEAD answered by a GET pattern without a body

- **GIVEN** a body answer under `GET api.test/users/{id}`
- **WHEN** the client sends `HEAD https://api.test/users/42`
- **THEN** it gets the answer's status and headers and an empty body

#### Scenario: Bare host matched as the root path

- **GIVEN** an answer under `GET api.test/{$}`
- **WHEN** the client sends `GET https://api.test`, with an empty path
- **THEN** that pattern answers it

#### Scenario: Query ignored for matching

- **WHEN** the client sends `GET https://api.test/users/42?expand=true` against `GET api.test/users/{id}`
- **THEN** that pattern answers it

### Requirement: Invalid or conflicting patterns fail the test

Registering a pattern that ServeMux would reject, one that conflicts with an already registered pattern, or one whose host has a port, which could never match since requests are matched without their port, SHALL fail the test at registration, naming the pattern.

#### Scenario: Conflicting patterns

- **GIVEN** an answer under `GET api.test/users/{id}`
- **WHEN** an answer is registered under `GET api.test/users/{name}`
- **THEN** the test fails, naming the second pattern

#### Scenario: Pattern host with a port

- **WHEN** strays are allowed under `127.0.0.1:54321/`
- **THEN** the test fails, naming the pattern and saying patterns match hosts without their port

### Requirement: Stray requests fail the test

A request no pattern matches, one matched by a sequence with no answers left, and one whose URL lacks an http or https scheme or a host, which no transport could send, SHALL fail the test at the moment it's sent, naming its method and URL. The caller SHALL also get an error matching an exported sentinel, and no response. The test SHALL fail even when the caller discards the error.

#### Scenario: Unmatched request

- **GIVEN** no pattern matching `POST https://api.test/orders`
- **WHEN** the client sends it
- **THEN** the test fails naming `POST https://api.test/orders`, and the client's call returns an error matching the sentinel

#### Scenario: Error swallowed by the caller

- **WHEN** code under test sends an unmatched request and ignores the error
- **THEN** the test still fails

#### Scenario: Path the mux would redirect

- **GIVEN** an answer under `GET api.test/users/` only
- **WHEN** the client sends `GET https://api.test/users`
- **THEN** the request counts as a stray rather than getting a redirect

#### Scenario: URL without a scheme or host

- **GIVEN** an answer under `GET /users`
- **WHEN** the client sends `GET /users`, with no scheme or host
- **THEN** the test fails, saying the URL lacks a scheme or host, the client's call returns an error matching the sentinel, and the request is recorded

### Requirement: Allowed strays reach the real transport

A request matching a pattern the test allowed as a stray, and no answer pattern, SHALL be sent through the transport the fake wraps, unchanged, and recorded. Allowing strays when the fake wraps no transport SHALL fail such a request as a stray.

#### Scenario: Local test server allowed

- **GIVEN** strays allowed for `127.0.0.1/` and an httptest server on 127.0.0.1
- **WHEN** the client sends a POST with a body to that server
- **THEN** the server receives the whole body and answers, and the request is recorded

### Requirement: Every request is recorded

A fake SHALL record every request it handles, answered or stray, in the order they were sent, with its method, URL, headers, body and the pattern that matched it, if any, an exhausted sequence's included. A test SHALL be able to read all records, or only those matched by one pattern. Recording SHALL be safe under concurrent requests.

#### Scenario: Retries recorded once each

- **GIVEN** a sequence answering 503 then 200
- **WHEN** a client that retries on 503 sends one request
- **THEN** two records exist for that pattern, in order

#### Scenario: Body readable after sending

- **WHEN** the client sends a request with a body
- **THEN** its record holds the whole body, however the client's transport consumed it

### Requirement: Recorded bodies decode through the codecs

A recorded body SHALL decode into a target through the first codec claiming its Content-Type's media type that can decode into the target. A missing or unclaimed content type, an empty body, claiming codecs that can't decode into the target, and a decode error SHALL each fail the test, showing the content type and the body.

#### Scenario: JSON body decoded

- **WHEN** the client sends `{"name":"a"}` as application/json and the test decodes its record into a struct
- **THEN** the struct holds `name` `a`

#### Scenario: Unclaimed content type

- **WHEN** the test decodes a record whose content type no codec claims
- **THEN** the test fails, showing the content type and the body

### Requirement: Value answers are negotiated like a server's

A value answer SHALL be encoded by the codec best matching the request's Accept header among the codecs able to encode the value, or by the first such codec when there's no Accept header, and SHALL carry that codec's media type as its Content-Type. A request whose Accept matches no such codec SHALL fail the test, naming the Accept header and the types on offer, and the caller SHALL get an error matching httpnegotiation's not-acceptable sentinel and no response.

#### Scenario: Accept picks the codec

- **GIVEN** a JSON codec and a second codec claiming `application/x-test`, and a value answer both can encode
- **WHEN** the client sends `Accept: application/x-test`
- **THEN** the response carries the second codec's encoding under `application/x-test`

#### Scenario: No Accept header

- **GIVEN** the same codecs, the JSON codec first, and the same value answer
- **WHEN** the client sends no Accept header
- **THEN** the response is JSON

#### Scenario: Client accepts nothing on offer

- **GIVEN** only a JSON codec and a value answer
- **WHEN** the client sends `Accept: application/x-test`
- **THEN** the test fails, naming the Accept header and application/json, and the client's call returns an error matching httpnegotiation's not-acceptable sentinel

### Requirement: Raw answers are sent as given

A status answer SHALL respond with that status and an empty body. A body answer SHALL respond with its status, its content type and its bytes unchanged, whatever the codecs. Headers set on either SHALL be sent.

#### Scenario: Malformed upstream body

- **WHEN** the client receives a body answer of `{"name":` under application/json
- **THEN** the response body is exactly `{"name":`

### Requirement: Failed connections look real

A failed-connection answer SHALL make the request fail with a `*net.OpError` wrapping a refused connection, so code and retry policies that check for network errors or `syscall.ECONNREFUSED` treat it as they would a real one.

#### Scenario: Refused connection

- **WHEN** a client gets a failed-connection answer
- **THEN** the error matches `syscall.ECONNREFUSED` and is a `*net.OpError`

### Requirement: Delays end with the request's context

A delayed answer SHALL wait its delay before answering, and SHALL return the request's context error as soon as that context ends, so a client's timeout and a caller's deadline apply to faked requests as to real ones. A matched request whose context has already ended SHALL be recorded and get that context's error, as from a real transport, without failing the test.

#### Scenario: Client timeout shorter than the delay

- **GIVEN** a client with a 50ms timeout and an answer delayed by 1s
- **WHEN** the client sends the request
- **THEN** the call fails within the timeout with the client's timeout error

#### Scenario: Context already cancelled

- **GIVEN** an answer under `GET api.test/users`
- **WHEN** the client sends `GET https://api.test/users` with a context already cancelled
- **THEN** the call returns an error matching the context's error, and the request is recorded

### Requirement: Sequences answer in turn

A sequence SHALL answer the requests matching its pattern with its answers in order, one each. Once every answer is used, a further matching request SHALL be a stray.

#### Scenario: Sequence exhausted

- **GIVEN** a sequence of one 200 answer
- **WHEN** the client sends two matching requests
- **THEN** the first gets 200, the second fails the test as a stray, and both are among the records matched by the sequence's pattern

### Requirement: Under fx every named client sends through the fake

Wired into an fx app, a fake SHALL decorate httpclient's Provider so every client it builds, named httpclient clients and the REST clients over them included, sends through the fake. The real Provider SHALL still build each client from its spec, so an invalid config or invalid settings fail as in production. Each client's middleware SHALL run around the fake on every attempt. The fake SHALL use the app's codec group, decorations included.

#### Scenario: Middleware runs around the fake

- **GIVEN** a named client with a middleware that sets a header
- **WHEN** the client sends a request the fake answers
- **THEN** the record carries the header

#### Scenario: Retries above the client reach the fake

- **GIVEN** a named client with a middleware that resends once on a 503, and a sequence answering 503 then 200
- **WHEN** the client sends a GET
- **THEN** it gets 200 and the fake recorded two requests

#### Scenario: Invalid config still fails

- **WHEN** a named client is provided with a spec whose settings set a negative timeout, in an app wired with a fake
- **THEN** startup fails with httpclient's error naming `Settings.Timeout`, as it would without the fake

### Requirement: Without fx a fake wraps a transport

A fake SHALL wrap a given round tripper for a client built by hand, answering through the codecs it was given and using the wrapped round tripper only for allowed strays. A fake given no codecs SHALL fail the test on a value answer or a record decode.

#### Scenario: Hand-built client

- **GIVEN** a fake with a JSON codec wrapping http.DefaultTransport
- **WHEN** an `http.Client` using the wrapped transport sends a request matching a value answer
- **THEN** it gets the value as JSON
