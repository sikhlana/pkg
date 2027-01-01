# Spec Delta

## MODIFIED Requirements

### Requirement: Proxy settings never come from the environment

A client SHALL NOT read `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` or their lowercase forms. With no proxy URL in its config, a client SHALL connect to every host directly. Directly, here and below, means through no proxy: a client with a dialer still connects through that.

#### Scenario: Environment proxy ignored
- **WHEN** `HTTPS_PROXY` and `HTTP_PROXY` name a proxy, and a client with no proxy configured chooses a proxy for `http://example.test/`
- **THEN** it chooses none, and the request would go directly to `example.test`

## ADDED Requirements

### Requirement: A client can connect through a named dialer

The config SHALL take the name of one of the app's dialers. Every connection the client makes SHALL then go through it, within
the client's dial timeout, leaving host names to be resolved on the dialer's far side, where loopback addresses are the far
side's own. Unset, the client SHALL connect as it does without dialers. A name no dialer has SHALL fail the client's build under
`dialer`.

#### Scenario: Through a dialer

- **GIVEN** a server whose name resolves only on the far side of the dialer private
- **WHEN** a client with `dialer: private` requests it, over http and over https
- **THEN** both requests succeed, and the https one over HTTP/2 when the server offers it

#### Scenario: A slow dialer

- **WHEN** a client with a dial timeout of 1s uses a dialer that doesn't answer
- **THEN** its request fails after 1s, not after the overall timeout

#### Scenario: A mistyped dialer

- **WHEN** a client's `dialer` names no dialer
- **THEN** its build fails, naming the key and the dialers there are, together with any other problem in its spec

### Requirement: A dialer and a proxy work together

A client with both a proxy and a dialer SHALL reach the proxy through the dialer, and the hosts that bypass the proxy through
the dialer too.

#### Scenario: A proxy behind a bastion

- **GIVEN** a proxy whose name resolves only on the far side of the dialer private
- **WHEN** a client with that proxy and `dialer: private` requests `http://example.test/`
- **THEN** the proxy receives the request
