# httpbroadcast Specification

## Purpose

Carries broadcast frames over HTTP between a service's replicas, each running a server of its own, finding its peers through a headless service's DNS name and accepting frames only from peers that authenticate.

## Requirements

### Requirement: Registered as the http backend

The module SHALL register a broadcast backend named `http`, configured from the `http` section of broadcast's config: `publish` holds the peers' service name and port and the HTTP client's operator config, and `subscribe` holds the server's operator config and the accepted keys. Its client and server SHALL be built at httpclient's and httpserver's default developer settings, and its retry limits and frame size limit SHALL be the module's developer settings.

#### Scenario: Not selected
- **WHEN** the module is listed and `mode` is another backend's
- **THEN** no server is bound, no client is built and no file is read

#### Scenario: The only backend
- **WHEN** the module is listed, no other broadcast backend is registered, and `mode` is unset
- **THEN** broadcasts travel over HTTP

#### Scenario: The client and server run at their modules' defaults
- **WHEN** the backend's halves open
- **THEN** the client uses httpclient's default timeouts and connection limits and the server httpserver's default timeouts, which the `publish` and `subscribe` sections hold no key for

### Requirement: Peers are found on every broadcast

Each broadcast SHALL resolve `publish.service` afresh and send the frame to every address it resolves to, on `publish.port`, concurrently. A name that resolves to nothing SHALL fail the broadcast.

#### Scenario: Three replicas
- **WHEN** the service name resolves to replicas A, B and C, and A broadcasts
- **THEN** B and C each receive the frame once, and A's own copy, if it reaches A, is dropped by the core

#### Scenario: A pod that went away
- **WHEN** a replica stops, and the next broadcast resolves the name again
- **THEN** the frame isn't sent to the stopped replica's address

### Requirement: A broadcast succeeds when another peer accepts it

The sender's own address SHALL NOT count towards success: a broadcast SHALL succeed when another peer accepts it or no other peer exists, and SHALL otherwise fail naming each peer that didn't. Unless the broadcast was cancelled, every peer that didn't accept SHALL be counted, and the first failure of each peer's run of failures, ended by its next acceptance, SHALL be logged.

#### Scenario: Only the sender accepts
- **WHEN** the name resolves to A, B and C, A broadcasts, A's own server accepts and B and C refuse
- **THEN** the broadcast fails, naming B and C

#### Scenario: A single replica
- **WHEN** the name resolves only to the sender's own address
- **THEN** the broadcast succeeds

#### Scenario: A peer failing repeatedly
- **WHEN** one peer refuses three broadcasts in a row, then accepts one, then refuses again
- **THEN** four failures are counted and two are logged

### Requirement: Retries only what certainly wasn't delivered

Sending to a peer SHALL be retried, up to the number of attempts the module's developer settings give (3 when unset), with jittered backoff capped at the maximum retry delay they give (1s when unset), only when the connection never opened or the peer answered that it isn't serving yet. Any other failure, a timeout after the request was sent included, SHALL NOT be retried, so no peer receives a frame twice.

#### Scenario: A peer still starting
- **WHEN** a peer answers 503 because its subscription isn't serving, then serves
- **THEN** a retry delivers the frame once

#### Scenario: A timeout after sending
- **WHEN** a peer accepts the connection and the request but no response arrives before the timeout
- **THEN** the frame isn't sent to that peer again

#### Scenario: An attempt limit from the developer's settings
- **WHEN** the module's developer settings give 2 attempts and a peer answers 503 to every one
- **THEN** the frame is tried on that peer twice

### Requirement: The server accepts frames and answers before handling them

The subscribe half SHALL serve one endpoint on a server of its own, bound and accepting when the subscription opens. It SHALL answer 503 whenever the subscription isn't serving, before it serves and through its drain, 401 to a peer that didn't authenticate, 415 to a body that isn't the frame's media type, 413 to a body over the size limit, 400 to a frame that doesn't decode, and 202 once a frame is queued, never a subscriber's result.

#### Scenario: Queued
- **WHEN** an authenticated peer posts a valid frame
- **THEN** the server answers 202 before any subscriber has run

#### Scenario: A failing subscriber
- **WHEN** a subscriber fails on a frame
- **THEN** the sender still received 202, and no error text reached it

### Requirement: Peers authenticate by mutual TLS or a pre-shared key

The subscribe half SHALL accept a frame only from a peer presenting a client certificate the server verifies and that names `subscribe.peer_name` among its DNS names, or a bearer key from `subscribe.pre_shared_keys`, and SHALL refuse to open with neither configured. The publish half SHALL send the first of `publish.pre_shared_keys` when it has keys. Keys SHALL be config values an operator may give from files, re-read as they rotate, and MAY travel over plain HTTP, in the clear.

#### Scenario: Rotating a key
- **WHEN** receivers accept keys `new` and `old`, and some senders still send `old`
- **THEN** frames sent with either key are accepted

#### Scenario: Neither configured
- **WHEN** the receiver runs with `mode` `http`, TLS without verified client certificates, and no keys
- **THEN** startup fails, naming the missing authentication

#### Scenario: Another workload's certificate
- **WHEN** a client presents a certificate from the server's client CA that doesn't name `subscribe.peer_name`, with no key
- **THEN** the server answers 401

#### Scenario: mTLS without a peer name
- **WHEN** the receiver relies on client certificates alone and `subscribe.peer_name` is empty
- **THEN** startup fails, naming the missing peer name

#### Scenario: A wrong key
- **WHEN** a peer posts a frame with a key the receiver doesn't accept
- **THEN** the server answers 401

### Requirement: TLS verifies peers under one shared name

With TLS enabled on the publish half, `publish.tls.server_name` SHALL be required when the backend is selected, since peers are dialled by address, and every peer's certificate SHALL be verified against that name.

#### Scenario: No server name
- **WHEN** `mode` is `http`, `publish.tls` is enabled with a CA, and `server_name` is empty
- **THEN** startup fails with a config problem under `http.publish.tls.server_name`

### Requirement: The frame size limit is a size

The subscribe half's frame size limit SHALL come from the module's developer settings, not operator config, as a byte
size, 1 MiB when unset, and SHALL bound the frames the server accepts.

#### Scenario: A frame size limit with a unit

- **GIVEN** a subscription whose developer settings set the frame size limit to 1 KiB
- **WHEN** an authenticated peer posts a frame whose body is larger than 1024 bytes
- **THEN** the server answers 413

#### Scenario: The default frame size limit

- **GIVEN** a subscription whose developer settings set no frame size limit
- **WHEN** an authenticated peer posts a frame whose body is larger than 1 MiB
- **THEN** the server answers 413

### Requirement: A broadcast cut short keeps its peers' answers

A broadcast whose context ends before every peer has answered SHALL be judged by the answers that arrived, as any other is. When it fails, its error SHALL match the context's error as well as naming each peer that didn't accept. A peer that hadn't answered by a deadline SHALL count as one that didn't accept; a cancelled broadcast SHALL neither count nor log any peer, since the sender gave up, not the peer.

#### Scenario: One peer accepts and one hangs until the deadline
- **WHEN** B accepts a broadcast and C never answers before the broadcast's deadline
- **THEN** the broadcast succeeds, and C's failure is counted as a timeout and logged

#### Scenario: Every peer hangs until the deadline
- **WHEN** no peer answers before the broadcast's deadline
- **THEN** the broadcast fails with an error matching the deadline's and naming each peer, and each is counted

#### Scenario: Cancelled after a peer accepted
- **WHEN** B accepts a broadcast, C hasn't answered, and the broadcast is cancelled
- **THEN** the broadcast succeeds, and C is neither counted nor logged

#### Scenario: Cancelled before any peer accepted
- **WHEN** a heartbeat is being sent, no peer has answered, and its replica stops
- **THEN** the send fails with an error matching the cancellation and naming each peer, and no peer is counted or logged

#### Scenario: A single replica that doesn't answer itself
- **WHEN** the name resolves only to the sender's own address, and its own server never answers before the broadcast's deadline
- **THEN** the broadcast succeeds
