# Spec Delta

## MODIFIED Requirements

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
