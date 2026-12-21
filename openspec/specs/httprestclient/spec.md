# httprestclient Specification

## Purpose

Calls REST APIs for an fx app: named resty clients declared in one call over an httpclient client of the same name, with an operator-configured base URL and a retry policy the developer sets, on top of httpclient's transport, TLS, proxy and middleware.

## Requirements

### Requirement: Spec validation

A REST client's config SHALL require an absolute http or https base URL without a query or fragment, beside the embedded httpclient config's keys, and its settings SHALL take the retry policy beside the embedded httpclient settings. A negative retry count or wait SHALL make the spec invalid, as SHALL a non-zero maximum wait below a non-zero wait. Every problem in the spec, the embedded config's, settings' and TLS section's included, SHALL be reported together, however the spec reached the app.

#### Scenario: No base URL
- **WHEN** an app loads a REST client config without `base_url`
- **THEN** startup fails, naming `base_url`

#### Scenario: A relative base URL
- **WHEN** a config sets `base_url` to `/api`
- **THEN** validating it fails, naming `base_url`

#### Scenario: A base URL that isn't an http URL
- **WHEN** a config sets `base_url` to `localhost:8080`, to `ftp://x`, or to `https://a.test/v1?k=1`
- **THEN** validating each fails, naming `base_url`

#### Scenario: Maximum below the wait
- **WHEN** a REST client's settings set a retry wait of 1s and a maximum wait of 500ms
- **THEN** its build fails, naming `Settings.RetryMaxWaitTime`

#### Scenario: Every problem at once
- **WHEN** a spec's config has no `base_url` and enables TLS with a cert but no key, and its settings set a retry count of `-1` and a timeout of `-1s`
- **THEN** building from it fails naming `base_url`, the TLS section, `Settings.RetryCount` and `Settings.Timeout` together

#### Scenario: Every problem at once under fx
- **WHEN** an app's constructor for REST client `billing` returns, without configloader, a spec whose config has no `base_url` and whose settings set a timeout of `-1s`, and a command injects either layer
- **THEN** startup fails naming `billing`, `base_url` and `Settings.Timeout` together

#### Scenario: One block for both layers
- **WHEN** an app loads a block with `base_url` and `proxy.url` side by side
- **THEN** the REST client uses the base URL, and its httpclient client sends through the proxy

#### Scenario: Retry keys in a config file
- **WHEN** an app loads a REST client config file that sets `retry_count`
- **THEN** loading fails with configloader's unknown-keys error, naming `retry_count`

### Requirement: Relative URLs join the base URL

A request with a relative URL SHALL go to the base URL with the request's path appended under the base URL's path, whether or not the path starts with `/`, and with its query kept. A request with an absolute URL SHALL go to that URL unchanged.

#### Scenario: Under the base path
- **WHEN** a client with `base_url` `https://api.test/v1` requests `users/7` and then `/users/7?expand=1`
- **THEN** the requests go to `https://api.test/v1/users/7` and `https://api.test/v1/users/7?expand=1`

#### Scenario: An absolute URL
- **WHEN** the same client requests `https://other.test/health`
- **THEN** the request goes to `https://other.test/health`

### Requirement: Retry is off unless the settings turn it on

With a zero retry count, a client SHALL send each request once, whatever the response or error. A zero retry wait SHALL mean 100ms or the maximum wait when one is set, whichever is smaller, and a zero maximum wait SHALL mean 2s or the retry wait, whichever is larger, so neither resolves to a wait above the maximum.

#### Scenario: No retry by default
- **WHEN** a client whose settings set no retry count requests a server that answers 503
- **THEN** the server receives one request and the caller gets the 503

#### Scenario: A wait above the default maximum
- **WHEN** a client's settings set a retry count of 2, a retry wait of 3s and no maximum wait
- **THEN** its build succeeds, and every retry waits at least 3s and at most the resolved maximum of 3s

#### Scenario: A maximum below the default wait
- **WHEN** a client's settings set a retry count of 3, a maximum wait of 50ms and no retry wait
- **THEN** its build succeeds, and its wait and maximum wait both resolve to 50ms

### Requirement: What a retry retries

With a retry count above zero, a request SHALL be retried, up to that many times, on a 429, on a 5xx other than 501, on a refused or reset connection, and on a temporary network error such as a timeout before the response headers arrive. It SHALL NOT be retried on another status, a 501, or a TLS certificate verification failure. Waits SHALL back off between the retry wait and the maximum wait.

#### Scenario: A transient 503
- **WHEN** a client with a retry count of 2 requests a server that answers 503 once and then 200
- **THEN** the caller gets the 200 and the server received two requests

#### Scenario: Retries run out
- **WHEN** a client with a retry count of 2 requests a server that always answers 500
- **THEN** the caller gets the 500 and the server received three requests

#### Scenario: A refused connection
- **WHEN** a client with a retry count of 1 requests an address nothing listens on, and a server starts listening there before the retry
- **THEN** the caller gets the server's response, which received one request

#### Scenario: A reset connection
- **WHEN** a client with a retry count of 1 requests a server that resets the first connection after reading its request and answers 200 on the next
- **THEN** the caller gets the 200 and the server accepted two connections

#### Scenario: Not retried
- **WHEN** a client with a retry count of 2 requests a server that answers 404, and another that answers 501
- **THEN** each server received one request

### Requirement: Retry-After is honoured

When a retried 429 or 503 carries a `Retry-After` header, in seconds or as an HTTP date, the wait before the next attempt SHALL be the header's delay, even beyond the maximum wait; only a deadline on the request's context bounds it. Other responses SHALL wait by the backoff.

#### Scenario: A 429 with Retry-After
- **WHEN** a client with a retry count of 1 and a maximum wait of 100ms gets a 429 with `Retry-After: 1`, then a 200
- **THEN** the second request arrives about one second after the first

#### Scenario: A long Retry-After under a deadline
- **WHEN** a client with a retry count of 1 gets a 503 with `Retry-After: 3600`, with a 200ms context deadline on the request
- **THEN** the request fails within about 200ms with an error matching `context.DeadlineExceeded`

### Requirement: Non-idempotent methods retry only when allowed

A request whose method isn't idempotent, such as POST or PATCH, SHALL NOT be retried unless the client's settings allow non-idempotent retries, in which case it SHALL be retried as an idempotent request is. The setting SHALL have no effect while the retry count is zero.

#### Scenario: A POST not retried
- **WHEN** a client with a retry count of 2 POSTs to a server that answers 503 once and then 200
- **THEN** the caller gets the 503 and the server received one request

#### Scenario: A POST retried when allowed
- **WHEN** the same client's settings also allow non-idempotent retries
- **THEN** the caller gets the 200 and the server received two requests

### Requirement: The overall timeout bounds each attempt

The overall timeout in the embedded httpclient settings SHALL bound each attempt, not the request as a whole, so a request with retries MAY take up to its attempts times the timeout plus the waits. A deadline on the request's context SHALL bound the request as a whole, retries and waits included.

#### Scenario: Each attempt bounded
- **WHEN** a client with a 100ms timeout and a retry count of 1 requests a server that answers the first request after 1s and the second at once
- **THEN** the caller gets the second response, and the first attempt ended after about 100ms

#### Scenario: A context deadline bounds the whole request
- **WHEN** a client with a retry count of 5 requests, with a 300ms context deadline, a server that always answers 503
- **THEN** the request fails within about 300ms with an error matching `context.DeadlineExceeded`

### Requirement: A REST client sits on an httpclient client of the same name

Under fx, every REST client SHALL be provided under a name and SHALL be injectable by it, and SHALL send its requests through the httpclient client of the same name, built from the httpclient config and settings its spec embeds. That client SHALL also be injectable through httpclient, unchanged by the REST client. A REST client SHALL be built only in a command that injects it or its httpclient client, and every failure to build it SHALL name it. Constructors SHALL accept annotations.

#### Scenario: Two layers, one name
- **WHEN** REST client `billing` is provided and a command injects both it and httpclient's `billing`
- **THEN** a request through the REST client is sent by the injected httpclient client, whose timeout and transport are as its spec set them
#### Scenario: Not built when not needed
- **WHEN** REST client `billing` has TLS enabled with a CA file that doesn't exist, and a command injects neither layer
- **THEN** that command starts and runs normally

#### Scenario: A build failure names the client
- **WHEN** a command injects REST client `billing`, whose CA file doesn't exist
- **THEN** startup fails with an error naming `billing` and matching `fs.ErrNotExist`

### Requirement: RoundTripper middleware runs on every attempt

Middleware added to the httpclient client of a REST client's name SHALL run on every attempt the REST client makes, retries included.

#### Scenario: Counting attempts
- **WHEN** REST client `billing` has a retry count of 2, httpclient middleware for `billing` counts requests, and the server answers 503, 503, then 200
- **THEN** the middleware counted three requests

### Requirement: Names are checked at startup

A REST client name that is empty or holds a character other than a lowercase letter, a digit, `-` or `_` SHALL fail startup with an error matching an exported sentinel. A name provided twice SHALL fail startup.

#### Scenario: An invalid name
- **WHEN** a REST client is provided under the name `billing:v2`
- **THEN** startup fails with an error matching the invalid-name sentinel

#### Scenario: A name provided twice
- **WHEN** REST client `billing` is provided twice
- **THEN** startup fails

#### Scenario: A capital or a dot
- **WHEN** a REST client is provided under the name `Billing`, or under `billing.v2`
- **THEN** startup fails with an error matching the invalid-name sentinel

### Requirement: resty logs nothing

A REST client SHALL NOT write resty's own log output anywhere, standard error included.

#### Scenario: A retried request
- **WHEN** a client retries a request and gives up, with standard error captured
- **THEN** nothing was written to standard error

### Requirement: A decoration of the Provider applies to every REST client

A decoration of the Provider at the app's root SHALL apply to every named REST client, and SHALL receive the spec and the httpclient client each is built from.

#### Scenario: Wrapping every client
- **WHEN** an app decorates the Provider to count builds and provides REST clients `billing` and `search`, both injected
- **THEN** the decoration counts two builds, each with its own spec

### Requirement: REST clients encode and decode through the app's codecs

A REST client SHALL encode a request body sent with a media type the app's codecs claim through that media type's chain, and SHALL decode a response carrying one into the request's result or error result through it, `application/json` included. A media type no codec claims SHALL encode and decode as without codecs.

#### Scenario: A protobuf response
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request with a proto message result gets a 200 with `Content-Type: application/x-protobuf`
- **THEN** the result holds the decoded message

#### Scenario: A JSON response into a plain proto message
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request whose result is a proto message implementing neither `json.Marshaler` nor `json.Unmarshaler` gets a 200 with `Content-Type: application/json` and body `{"tenantId":"t1"}`
- **THEN** the result's `tenant_id` holds `t1`

#### Scenario: A problem response
- **WHEN** a request gets a 404 with `Content-Type: application/problem+json`
- **THEN** its error result is decoded as JSON, as before

### Requirement: Accept follows the request's result

When at least one codec can decode the request's result, a REST client SHALL send, unless the request or client sets an Accept header, the first claimed media type of each such codec, in order, each listed once, with q-values falling by 0.1 after the first. A request without a result, or whose result no codec can decode, SHALL carry no Accept header unless the request or client sets one. Decode-only codecs SHALL NOT contribute.

#### Scenario: A protobuf result
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request is sent with a proto message as its result
- **THEN** it carries `Accept: application/x-protobuf, application/json;q=0.9`

#### Scenario: A plain-struct result
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request is sent with a plain struct as its result
- **THEN** it carries `Accept: application/json`

#### Scenario: No result
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request is sent without a result
- **THEN** it carries no Accept header

#### Scenario: Without protobuf
- **WHEN** the app lists only httpnegotiation's core module, and a request is sent with a proto message as its result
- **THEN** it carries `Accept: application/json`, and a JSON response is decoded through the message's JSON unmarshalling

#### Scenario: An Accept set by the caller
- **WHEN** a request sets `Accept: text/csv`
- **THEN** it's sent with `Accept: text/csv`

#### Scenario: An Accept set on the client
- **WHEN** a client's own headers include `Accept: application/json`, and a request with a proto message result is sent
- **THEN** it carries `Accept: application/json`

### Requirement: Content-Type follows the request's body

A REST client SHALL send a body that a codec can encode with the written media type and encoding of the first such codec, in order, unless the request or client sets a Content-Type. A `string`, `[]byte` or `io.Reader` body, and any body no codec can encode, SHALL be sent as without codecs.

#### Scenario: A protobuf body
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request is sent with a proto message body and no Content-Type
- **THEN** it carries `Content-Type: application/x-protobuf` and the message's protobuf encoding

#### Scenario: A Content-Type set by the caller
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request with a plain proto message body sets `Content-Type: application/json`
- **THEN** the body is sent with the proto3 JSON mapping

#### Scenario: A plain-struct body
- **WHEN** the app lists httpnegotiation's core module, and a request is sent with a plain struct body and no Content-Type
- **THEN** it carries `Content-Type: application/json; charset=utf-8` and the struct's JSON encoding

#### Scenario: A byte-slice body
- **WHEN** the app lists httpnegotiation's core module, and a request is sent with a `[]byte` PNG image as its body and no Content-Type
- **THEN** it carries the type resty detects, `image/png`, and the bytes as they are

#### Scenario: A string body
- **WHEN** the app lists httpnegotiation's core module, and a request is sent with a string body and no Content-Type
- **THEN** it carries `Content-Type: text/plain; charset=utf-8` and the string as it is

### Requirement: REST clients without fx take codecs

A REST client built without fx SHALL use the codecs it's given, and none when given none, encoding and decoding then as without codecs. Codecs with equal order whose claims overlap SHALL fail the build with an error matching httpnegotiation's `ErrDuplicateMediaType`.

#### Scenario: Standalone with protobuf
- **WHEN** a REST client is built without fx with the core and protobuf codecs, and a request with a proto message result is sent
- **THEN** it carries `Accept: application/x-protobuf, application/json;q=0.9`

#### Scenario: A duplicate codec
- **WHEN** a REST client is built with two codecs claiming `application/x-protobuf` at the same order
- **THEN** the build fails with `ErrDuplicateMediaType`

### Requirement: A constructor that returns no spec fails startup

A REST client's constructor that doesn't return the module's spec, such as one returning a bare config, SHALL fail startup in every command, without building either layer, with an error matching an exported sentinel that names the client.

#### Scenario: A constructor returning a config
- **WHEN** REST client `billing` is provided with a constructor returning a config rather than a spec, and a command injects neither layer
- **THEN** that command's startup fails with an error matching the invalid-build sentinel, naming `billing`
