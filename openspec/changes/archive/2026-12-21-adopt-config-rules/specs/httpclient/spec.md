# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: Every config problem is reported together`
- TO: `### Requirement: Every problem with a client's spec is reported together`

## MODIFIED Requirements

### Requirement: Timeout defaults and validation

A client's settings, given in its spec, SHALL take an overall timeout and dial, keep-alive, TLS handshake, response header and idle connection timeouts; its operator config SHALL NOT. The overall, dial, keep-alive, TLS handshake and idle connection timeouts SHALL fall back to 30s, 30s, 30s, 10s and 90s when zero; a zero response header timeout SHALL leave that phase bounded only by the overall timeout. A negative timeout SHALL fail the client's build, naming its Go field path.

#### Scenario: Zero timeouts use the defaults
- **WHEN** a client is built from a spec with zero settings
- **THEN** its exchanges are bounded by a 30s overall timeout, its dials by 30s and its TLS handshakes by 10s

#### Scenario: A negative timeout
- **WHEN** a client's settings set a dial timeout of `-1s`
- **THEN** its build fails, naming `Settings.DialTimeout`

#### Scenario: Loaded through configloader
- **WHEN** an app loads a client config file that sets `timeout`
- **THEN** loading fails with configloader's unknown-keys error, naming `timeout`

### Requirement: Every problem with a client's spec is reported together

Every problem with a client's spec, in its config or in its settings, SHALL be reported together: a negative timeout or limit SHALL NOT hide another, or the TLS section's.

#### Scenario: Every problem at once
- **WHEN** a client's settings set a timeout of `-1s` and a maximum of `-1` idle connections, and its config enables TLS with a cert but no key
- **THEN** its build fails naming `Settings.Timeout`, `Settings.MaxIdleConns` and the TLS section together

### Requirement: The overall timeout always bounds an exchange

The overall timeout SHALL bound every exchange, from sending the request to reading the end of the response body, including redirects. It SHALL NOT be possible to turn it off through a client's settings: zero means the default, and negative is invalid. A caller that needs a longer exchange SHALL set a larger timeout or a context deadline, which bounds the exchange too.

#### Scenario: A slow server
- **WHEN** a client with a 100ms timeout requests from a server that waits 1s before responding
- **THEN** the request fails after about 100ms with an error reporting a timeout

#### Scenario: A slow body
- **WHEN** a client with a 100ms timeout receives headers at once and then a body that takes 1s to arrive
- **THEN** reading the body fails after about 100ms

### Requirement: Connection pool limits

A client's settings SHALL take the maximum idle connections in total, the maximum idle connections per host and the maximum connections per host; its operator config SHALL NOT. A zero limit SHALL leave net/http's default in place: 100 idle in total, 2 idle per host and no limit on connections per host. A negative limit SHALL fail the client's build, naming its Go field path.

#### Scenario: Raising the idle connections per host
- **WHEN** a client's settings allow 16 idle connections per host and 16 concurrent requests to one host complete
- **THEN** the next 16 concurrent requests to that host reuse those connections rather than dialling

#### Scenario: Limiting connections per host
- **WHEN** a client's settings allow 1 connection per host and two requests to one host are sent concurrently
- **THEN** the second waits until the first's connection is free

#### Scenario: A negative limit
- **WHEN** a client's settings set a maximum of `-1` idle connections
- **THEN** its build fails, naming `Settings.MaxIdleConns`

#### Scenario: A limit in a config file
- **WHEN** an app loads a client config file that sets `max_conns_per_host`
- **THEN** loading fails with configloader's unknown-keys error, naming `max_conns_per_host`

### Requirement: Clients are named and built only where injected

Under fx, every client SHALL be provided under a name and SHALL be injectable by it. A client's constructor SHALL return its spec, the operator's config beside the developer's settings, and the module SHALL build the client from it through the app's Provider. A client SHALL be built, and its constructor, middleware constructors and files touched, only in a command that injects it. Every failure to build a client SHALL name it. Constructors SHALL accept annotations for their inputs and hooks.

#### Scenario: Not built when not needed
- **WHEN** client `billing` has TLS enabled with a CA file that doesn't exist, and a command doesn't inject `billing`
- **THEN** that command starts and runs normally

#### Scenario: A build failure names the client
- **WHEN** a command injects client `billing`, whose CA file doesn't exist
- **THEN** startup fails with an error naming `billing` and matching `fs.ErrNotExist`

#### Scenario: Two clients, two configs
- **WHEN** clients `billing` and `search` are provided with specs whose settings set timeouts of 1s and 5s
- **THEN** each injected client is bounded by its own timeout

### Requirement: Names that match no client fail startup

Adding middleware for a name that no client is provided under SHALL fail startup with an error matching an exported sentinel that carries the name, in every command, without building any client. A client or middleware name that is empty or holds a character other than a lowercase letter, a digit, `-` or `_` SHALL fail startup with an error matching an exported sentinel. A name provided twice SHALL fail startup.

#### Scenario: A misspelled name
- **WHEN** middleware is added for `biling` and only `billing` is provided
- **THEN** startup fails with an error matching the unknown-client sentinel, naming `biling`

#### Scenario: An invalid name
- **WHEN** a client is provided under the name `billing:v2`
- **THEN** startup fails with an error matching the invalid-name sentinel

#### Scenario: A capital or a dot
- **WHEN** a client is provided under the name `Billing`, or middleware is added for `billing.v2`
- **THEN** startup fails with an error matching the invalid-name sentinel

### Requirement: A decoration of the Provider applies to every client

A decoration of the Provider at the app's root SHALL apply to every named client, and SHALL receive the spec each client is built from and the per-build options the module passes, the client's name included.

#### Scenario: Wrapping every client
- **WHEN** an app decorates the Provider to count builds and provides clients `billing` and `search`, both injected
- **THEN** the decoration counts two builds, each with its own spec, and sees each client's name

### Requirement: The reload interval is developer wiring

The least time between checks of a client's rotating files, TLS material and proxy URL alike, SHALL come from the client's settings, set per client in its spec, not from config, and SHALL default to 30s. A negative interval SHALL fail the build of a client that has a file to check, naming its Go field path.

#### Scenario: A shorter interval
- **WHEN** a client whose settings set a 10ms reload interval is built and its proxy URL file rotates to a second test proxy
- **THEN** a request to `http://example.test/` sent 20ms later goes through the second test proxy

#### Scenario: A negative interval
- **WHEN** a client with a file-backed proxy URL is built from settings with a reload interval of `-1s`
- **THEN** the build fails, naming `Settings.ReloadInterval`

#### Scenario: Per client
- **WHEN** clients `billing` and `search` both have file-backed proxy URLs, and only `billing`'s settings set a 10ms reload interval
- **THEN** after both files rotate, a request from `billing` sent 20ms later goes through its new proxy, and one from `search` still goes through its old one

## ADDED Requirements

### Requirement: A constructor that returns no spec fails startup

A client's constructor that doesn't return the module's spec, such as one returning a bare config, SHALL fail startup in every command, without building any client, with an error matching an exported sentinel that names the client.

#### Scenario: A constructor returning a config
- **WHEN** client `billing` is provided with a constructor returning a config rather than a spec, and a command doesn't inject `billing`
- **THEN** that command's startup fails with an error matching the invalid-build sentinel, naming `billing`
