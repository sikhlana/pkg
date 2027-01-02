# httpbroadcast Specification Delta

## MODIFIED Requirements

### Requirement: Registered as the http backend

The module SHALL register a broadcast backend named `http`, configured from the `http` section of broadcast's config: `publish` holds the peers' service name and port and the HTTP client's operator config, and `subscribe` holds the server's operator config and the accepted keys. Its client and server SHALL be built at httpclient's and httpserver's default developer settings, and its retry limits and frame size limit SHALL be the module's developer settings.

#### Scenario: Not selected
- **WHEN** the module is listed and `backend` is another backend's
- **THEN** no server is bound, no client is built and no file is read

#### Scenario: The only backend
- **WHEN** the module is listed, no other broadcast backend is registered, and `backend` is unset
- **THEN** broadcasts travel over HTTP

#### Scenario: The client and server run at their modules' defaults
- **WHEN** the backend's halves open
- **THEN** the client uses httpclient's default timeouts and connection limits and the server httpserver's default timeouts, which the `publish` and `subscribe` sections hold no key for

### Requirement: Peers authenticate by mutual TLS or a pre-shared key

The subscribe half SHALL accept a frame only from a peer presenting a client certificate the server verifies and that names `subscribe.peer_name` among its DNS names, or a bearer key from `subscribe.pre_shared_keys`, and SHALL refuse to open with neither configured. The publish half SHALL send the first of `publish.pre_shared_keys` when it has keys. Keys SHALL be config values an operator may give from files, re-read as they rotate, and MAY travel over plain HTTP, in the clear.

#### Scenario: Rotating a key
- **WHEN** receivers accept keys `new` and `old`, and some senders still send `old`
- **THEN** frames sent with either key are accepted

#### Scenario: Neither configured
- **WHEN** the receiver runs with `backend` `http`, TLS without verified client certificates, and no keys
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

With TLS enabled on the publish half, `publish.tls.server_name` SHALL be required when the backend is picked and used, since peers are dialled by address, and every peer's certificate SHALL be verified against that name.

#### Scenario: No server name
- **WHEN** `backend` is `http`, the app broadcasts, `publish.tls` is enabled with a CA, and `server_name` is empty
- **THEN** startup fails with a config problem under `broadcast.http.publish.tls.server_name`
