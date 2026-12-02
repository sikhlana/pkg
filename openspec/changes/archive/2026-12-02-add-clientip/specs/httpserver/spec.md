## ADDED Requirements

### Requirement: Trusted proxies are configured per server

A server's config SHALL take trusted proxies under `trusted_proxies`: switches for Cloudflare's published ranges, loopback, link-local and private ranges, each off by default, and `additional`, a list where each entry is an IP address or a CIDR range. An `additional` entry that is neither SHALL make the config invalid, named by its key and index, and SHALL be reported with the config's other field problems. Each server's trusted proxies SHALL apply only to that server.

#### Scenario: Nothing trusted by default
- **WHEN** a server is built from a config with no `trusted_proxies` section
- **THEN** it trusts no proxy

#### Scenario: A malformed additional entry
- **WHEN** an app loads a server config whose `trusted_proxies.additional` is `["10.0.0.0/8", "proxy.internal"]`
- **THEN** startup fails, naming `trusted_proxies.additional[1]`

#### Scenario: Reported with the other field problems
- **WHEN** a server config has port `65536` and `trusted_proxies.additional` of `["nope"]`
- **THEN** validating it reports both the port and `trusted_proxies.additional[0]`

#### Scenario: Two servers, two trust settings
- **WHEN** server `public` trusts Cloudflare, server `internal` trusts nothing, and each receives a request from a Cloudflare address with `X-Forwarded-For: 203.0.113.7`
- **THEN** `public` resolves the client IP `203.0.113.7`, and `internal` resolves the Cloudflare address

### Requirement: The client IP is resolved through trusted proxies

For every request a server serves whose remote address is trusted, the module SHALL resolve the client IP as the rightmost `X-Forwarded-For` entry outside the server's trusted proxies, reading the header across all its lines. It SHALL fall back to the remote address without its port when the server trusts nothing, the header is missing, or every entry it looks at is trusted. Resolution SHALL work at any point in the request, including in middleware of any order.

#### Scenario: Behind a trusted proxy chain
- **WHEN** a server trusting Cloudflare receives a request from a Cloudflare address with `X-Forwarded-For: 6.6.6.6, 203.0.113.7, 172.68.1.1`, where `172.68.1.1` is a Cloudflare address
- **THEN** the client IP is `203.0.113.7`

#### Scenario: A forged header on an untrusting server
- **WHEN** a server trusting nothing receives a request from `10.0.0.5:51000` with `X-Forwarded-For: 203.0.113.9`
- **THEN** the client IP is `10.0.0.5`

#### Scenario: Every entry trusted
- **WHEN** a server trusting private ranges receives a request from `10.0.0.5:51000` with `X-Forwarded-For: 10.0.0.7, 192.168.1.2`
- **THEN** the client IP is `10.0.0.5`

#### Scenario: No forwarding header
- **WHEN** a server trusting Cloudflare receives a request from `198.51.100.4:443` with no `X-Forwarded-For`
- **THEN** the client IP is `198.51.100.4`

#### Scenario: An unparseable entry where the client should be
- **WHEN** a server trusting Cloudflare receives a request from a Cloudflare address with `X-Forwarded-For: 203.0.113.7, garbage`
- **THEN** the client IP is the Cloudflare address

#### Scenario: Resolved from the outermost middleware
- **WHEN** a server trusting Cloudflare has middleware at the lowest order that records the client IP, and a request arrives from a Cloudflare address with `X-Forwarded-For: 203.0.113.7`
- **THEN** the middleware records `203.0.113.7`

#### Scenario: A header split across lines
- **WHEN** a server trusting Cloudflare receives a request from a Cloudflare address with two `X-Forwarded-For` lines, `6.6.6.6` then `203.0.113.7`
- **THEN** the client IP is `203.0.113.7`

### Requirement: The forwarding header is honoured only from a trusted peer

The module SHALL treat the remote address as the last hop. When it is outside the server's trusted proxies, the client IP SHALL be the remote address without its port, and `X-Forwarded-For` SHALL be ignored.

#### Scenario: A forged header from an untrusted peer
- **WHEN** a server trusting Cloudflare receives a request from `198.51.100.4:443`, which is not a Cloudflare address, with `X-Forwarded-For: 203.0.113.7`
- **THEN** the client IP is `198.51.100.4`

#### Scenario: Behind Cloudflare, a translating load balancer and an ingress
- **WHEN** a server trusting Cloudflare and private ranges receives a request from the ingress at `10.42.0.15:8080` with `X-Forwarded-For: 203.0.113.7, 10.1.2.3`, where `10.1.2.3` is the load balancer the ingress saw in place of Cloudflare's edge
- **THEN** the client IP is `203.0.113.7`

### Requirement: The forwarding header is read within a bound

Resolution SHALL consider only the last 20 `X-Forwarded-For` entries, across every line of the header, so a long forged header costs no more than a short one. The remote address is checked on its own and doesn't count towards the 20. When all 20 are trusted, the client IP SHALL fall back to the remote address.

#### Scenario: A long forged header
- **WHEN** a server trusting private ranges receives a request from `10.0.0.5:51000` whose `X-Forwarded-For` holds `203.0.113.7` followed by 20 private addresses
- **THEN** the client IP is `10.0.0.5`, not `203.0.113.7`

#### Scenario: Within the bound
- **WHEN** the same server receives `X-Forwarded-For` holding `203.0.113.7` followed by 19 private addresses
- **THEN** the client IP is `203.0.113.7`

### Requirement: The client IP outside a server is the remote address

A request no server served, or one whose context doesn't come from the one its server gave it, SHALL resolve to its remote address without its port, ignoring forwarding headers.

#### Scenario: A request built in a test
- **WHEN** the client IP is resolved for a request built with `httptest.NewRequest`, remote address `192.0.2.1:1234` and `X-Forwarded-For: 203.0.113.7`
- **THEN** the client IP is `192.0.2.1`

#### Scenario: A handler that replaced the context
- **WHEN** a handler on a server trusting Cloudflare replaces its request's context with `context.Background()`, and the request came from a Cloudflare address with `X-Forwarded-For: 203.0.113.7`
- **THEN** the client IP resolved from the replaced request is the Cloudflare address
