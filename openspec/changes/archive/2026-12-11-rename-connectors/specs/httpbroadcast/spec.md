# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: Registered as the http connector`
- TO: `### Requirement: Registered as the http backend`

## MODIFIED Requirements

### Requirement: Registered as the http backend

The module SHALL register a broadcast backend named `http`, configured from the `http` section of broadcast's config: `publish` holds the peers' service name and port, the HTTP client's settings and the retry limits, and `subscribe` holds the server's settings and the accepted keys.

#### Scenario: Not selected
- **WHEN** the module is listed and `mode` is another backend's
- **THEN** no server is bound, no client is built and no file is read

### Requirement: TLS verifies peers under one shared name

With TLS enabled on the publish half, `publish.tls.server_name` SHALL be required when the backend is selected, since peers are dialled by address, and every peer's certificate SHALL be verified against that name.

#### Scenario: No server name
- **WHEN** `mode` is `http`, `publish.tls` is enabled with a CA, and `server_name` is empty
- **THEN** startup fails with a config problem under `http.publish.tls.server_name`
