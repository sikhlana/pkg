## RENAMED Requirements

- FROM: `### Requirement: A server's constructor gives its config and handler`
- TO: `### Requirement: A server's constructor gives its config, settings and handler`

## MODIFIED Requirements

### Requirement: Config defaults and validation

A server config SHALL take a host, a hostname or IP address that MAY be empty to listen on every interface, and a port from 0 to 65535, where 0 picks a free port; any other host or port SHALL make the config invalid, naming its field. A zero shutdown timeout SHALL fall back to its default. A negative one SHALL make it invalid with an error matching an exported sentinel naming the field. A config loaded through configloader SHALL be validated at startup.

#### Scenario: Zero timeouts use the defaults
- **WHEN** a server is built from a spec whose config sets only a host and whose settings set nothing
- **THEN** it serves with a 5s read timeout, a 5s read header timeout, a 10s write timeout, a 60s idle timeout and a 10s shutdown timeout

#### Scenario: A malformed host or port
- **WHEN** an app loads a server config whose host is `localhost:80`, or whose port is `65536`
- **THEN** startup fails, naming the host or the port field

#### Scenario: A negative timeout
- **WHEN** a config sets `shutdown_timeout` to `-1s`
- **THEN** validating it fails with an error matching the negative-timeout sentinel, naming `shutdown_timeout`

### Requirement: A server's constructor gives its config, settings and handler

A server's constructor SHALL return its spec, the operator's config, the developer's settings and the handler, and the module SHALL build the server from it through the app's Provider. A constructor giving no handler, or a nil pointer or function as one, SHALL fail startup with an error matching the nil-handler sentinel, and one returning anything but the spec with an error matching the invalid-build sentinel, each naming the server. Every other failure to build it SHALL name it too.

#### Scenario: A constructor returns no server
- **WHEN** the constructor for server `api` gives a spec with no handler, so no server can be built, and a command runs `api`
- **THEN** startup fails with an error matching the nil-handler sentinel, naming `api`

#### Scenario: A constructor returning the config
- **WHEN** the constructor for server `api` returns the server's config, or a pointer to its spec, rather than the spec
- **THEN** startup fails with an error matching the invalid-build sentinel, naming `api`

### Requirement: Names hold only safe characters

A name SHALL be non-empty and hold only lowercase letters, digits, `-` and `_`; providing a server, providing middleware or opting in to running under any other name SHALL fail startup with an error matching the invalid-name sentinel that names it. Every valid name SHALL work, whatever words it holds.

#### Scenario: An invalid name
- **WHEN** a server is provided as `a b`, or middleware is provided for `a:b`, or a command opts in to running the empty name
- **THEN** startup fails with an error matching the invalid-name sentinel, naming the name

#### Scenario: A name with a capital or a dot
- **WHEN** a server is provided as `API`, or middleware is provided for `api.v1`, or a command opts in to running `Admin`, and no server has the middleware's or runner's name
- **THEN** startup fails with an error matching the invalid-name sentinel, naming the name, not the unknown-server sentinel

#### Scenario: A name that matches an internal word
- **WHEN** a server is provided as `built` and a command runs it
- **THEN** the server binds and serves like any other

### Requirement: The TLS reload interval is developer wiring

A server's TLS reload interval SHALL come from that server's developer settings, not operator config, and SHALL be passed to tlsconfig unchanged. A server whose settings leave it zero SHALL use tlsconfig's default. A negative interval SHALL fail the build with tlsconfig's negative-reload-interval error.

#### Scenario: A short interval
- **WHEN** a server with TLS enabled is built from settings with a reload interval of 100 milliseconds, its key pair files are replaced, and a client connects after 100 milliseconds
- **THEN** the connection is served with the new certificate

#### Scenario: No interval set
- **WHEN** a server with TLS enabled is built from settings with no reload interval, and its key pair files are replaced
- **THEN** a client connecting straight away is served with the old certificate

#### Scenario: Through a decoration
- **WHEN** an app decorates the Provider, passing each server's spec on, and server `api` with TLS enabled has a reload interval in its settings
- **THEN** `api` refreshes its key pair at that interval

#### Scenario: A negative interval
- **WHEN** a server with TLS enabled is built from settings with a reload interval of -1s
- **THEN** the build fails with an error matching tlsconfig's negative-reload-interval error, naming `Settings.TLSReloadInterval`

### Requirement: The drain delay is developer wiring

A server's drain delay SHALL come from that server's developer settings, not operator config, and SHALL default to zero. A server's config SHALL NOT accept a drain delay. A negative drain delay SHALL fail the build with an error matching an exported sentinel. The shutdown timeout SHALL start once the drain delay has passed, so the two add up.

#### Scenario: The delay is set at build time
- **WHEN** a server is built from settings with a drain delay of 5s
- **THEN** it keeps accepting for 5s after its context ends, then drains

#### Scenario: Through a decoration
- **WHEN** an app decorates the Provider, passing each server's spec on, and server `api` has a drain delay in its settings
- **THEN** `api` keeps accepting for that delay after its context ends

#### Scenario: A drain delay in the config file
- **WHEN** the config file sets `drain_delay` in a server's section
- **THEN** loading the config fails naming the key as unknown

#### Scenario: A negative delay fails the build
- **WHEN** a server is built from settings with a drain delay of -1s
- **THEN** the build fails with an error matching the negative-drain-delay sentinel, naming `Settings.DrainDelay`

### Requirement: Unencrypted HTTP/2 is per-server wiring

A server SHALL be buildable with unencrypted HTTP/2 enabled in that server's developer settings, and never by its config. Built so with TLS disabled, it SHALL accept HTTP/2 with prior knowledge beside HTTP/1.1. With TLS enabled the setting SHALL change nothing. Under fx, a named server's settings SHALL enable it for that server alone.

#### Scenario: Prior-knowledge HTTP/2 over plaintext

- **GIVEN** a server whose settings enable unencrypted HTTP/2, with TLS disabled
- **WHEN** a client connects speaking HTTP/2 with prior knowledge
- **THEN** the request is served over HTTP/2

#### Scenario: HTTP/1.1 still served

- **GIVEN** a server whose settings enable unencrypted HTTP/2, with TLS disabled
- **WHEN** a client sends an HTTP/1.1 request
- **THEN** it's served over HTTP/1.1

#### Scenario: One named server only

- **GIVEN** named servers `grpc`, whose settings enable unencrypted HTTP/2, and `api`, whose settings don't, both without TLS
- **WHEN** a client speaks HTTP/2 with prior knowledge to each
- **THEN** `grpc` serves it over HTTP/2 and `api` doesn't

#### Scenario: Not an operator setting

- **WHEN** the config file sets `unencrypted_http2` in a server's section
- **THEN** loading the config fails naming the key as unknown

## ADDED Requirements

### Requirement: Request timeouts are developer settings

A server's read, read header, write and idle timeouts SHALL come from the developer's settings in the server's spec, and operator config SHALL hold none of them. A zero timeout SHALL mean its default, and a negative one SHALL fail the server's build with an error matching the negative-timeout sentinel, naming its settings field.

#### Scenario: Set by the developer
- **WHEN** a server is built from a spec whose settings set a 1s write timeout and leave the other timeouts zero
- **THEN** it serves with a 1s write timeout and the default read, read header and idle timeouts

#### Scenario: A negative setting
- **WHEN** a server is built from a spec whose settings set a read timeout of -1s
- **THEN** the build fails with an error matching the negative-timeout sentinel, naming `Settings.ReadTimeout`

#### Scenario: Not operator config
- **WHEN** the config file sets `read_timeout` or `write_timeout` in a server's section
- **THEN** loading the config fails naming the key as unknown
