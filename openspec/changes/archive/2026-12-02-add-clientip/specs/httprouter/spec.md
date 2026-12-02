## RENAMED Requirements

- FROM: `### Requirement: The client IP is the remote address`
- TO: `### Requirement: The client IP follows the server's trusted proxies`

## MODIFIED Requirements

### Requirement: The client IP follows the server's trusted proxies

The client IP a handler or router middleware sees SHALL be the one httpserver resolves for the request, through the serving server's trusted proxies. A router whose server trusts nothing, or one serving requests outside httpserver, SHALL report the host of the remote address, ignoring forwarding headers.

#### Scenario: A forged forwarding header
- **WHEN** a request from 10.0.0.5 carries `X-Forwarded-For: 203.0.113.9`, and the server trusts nothing
- **THEN** the handler sees the client IP `10.0.0.5`

#### Scenario: Behind a trusted proxy
- **WHEN** a server declared through the router trusts Cloudflare, and a request from a Cloudflare address carries `X-Forwarded-For: 6.6.6.6, 203.0.113.7`
- **THEN** the handler sees the client IP `203.0.113.7`

#### Scenario: A router served outside httpserver
- **WHEN** a router built without fx is served by net/http's test server, and a request carries `X-Forwarded-For: 203.0.113.9`
- **THEN** the handler sees the host of the request's remote address
