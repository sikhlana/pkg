## MODIFIED Requirements

### Requirement: Config defaults and validation

A router's config SHALL carry its server's config, validated as httpserver defines, beside its own keys, and validating it SHALL report the problems of both, each under its config key. A zero body limit SHALL mean 1 MiB and a zero context timeout SHALL mean 2.5s. A negative body limit or context timeout SHALL fail the router's build with an error naming its settings field. A config loaded through configloader SHALL be validated at startup.

#### Scenario: Zero values use the defaults
- **WHEN** a router is built from settings that set neither a body limit nor a context timeout
- **THEN** it accepts request bodies up to 1 MiB and ends each request's context after 2.5s

#### Scenario: Server and router problems together
- **WHEN** a config sets a negative `shutdown_timeout` and enables CORS without any allowed origin
- **THEN** validating it fails with both problems, matching httpserver's negative-timeout sentinel under `shutdown_timeout` and httprouter's missing-origins sentinel under `cors.allow_origins`

#### Scenario: One block for a server
- **WHEN** an app loads a section setting `port`, `cors.enabled` and `cors.allow_origins` side by side
- **THEN** the server listens on that port and its router installs CORS for those origins

#### Scenario: A negative setting
- **WHEN** a router's settings set a negative context timeout, and a command builds its server
- **THEN** startup fails with an error naming `Settings.ContextTimeout`

### Requirement: Shape problems are reported first

Validating a router's config SHALL report every field-shape violation together, the server's host and port among them. The router's cross-field checks, and the server's own, SHALL be reported once the config has no shape violation.

#### Scenario: Shape problems together
- **WHEN** a config sets `port` to 70000 and `host` to `localhost:80`, and enables CORS without any allowed origin
- **THEN** validating it fails with the `port` and `host` violations together, and the missing origins are reported once those are fixed

### Requirement: CORS only when enabled

The router SHALL handle cross-origin requests only when its config enables CORS. Enabled, the config SHALL list at least one allowed origin and write each origin but `*` as `scheme://host[:port]` without a path, query or fragment, or be invalid; pairing `*` with credentials the router's settings allow SHALL fail the router's build. Each problem's error SHALL match an exported sentinel. Disabled CORS SHALL NOT be checked, so an operator can stage it.

#### Scenario: Disabled by default
- **WHEN** a router built from a config with no CORS settings receives a preflight request from another origin
- **THEN** the response carries no Access-Control-Allow-Origin header

#### Scenario: An allowed origin
- **WHEN** CORS is enabled for `https://app.example.com` and a preflight request comes from that origin
- **THEN** the response allows it, with Access-Control-Allow-Origin set to `https://app.example.com`

#### Scenario: Wildcard with credentials
- **WHEN** a config enables CORS with the origin `*`, the router's settings allow credentials, and a command builds its server
- **THEN** startup fails with an error matching the wildcard-credentials sentinel

#### Scenario: No origins
- **WHEN** a config enables CORS without any allowed origin
- **THEN** validating it fails with an error matching the missing-origins sentinel

#### Scenario: A malformed origin
- **WHEN** a config enables CORS for `app.example.com` or `https://app.example.com/path`
- **THEN** validating it fails with an error matching the invalid-origin sentinel under `cors.allow_origins`

#### Scenario: Well-formed origins
- **WHEN** a config enables CORS for `https://app.example.com` and `http://localhost:8080`
- **THEN** validating it succeeds

#### Scenario: A staged, invalid block
- **WHEN** a config's CORS settings list `*` and `app.example.com` but leave CORS disabled, and the router's settings allow credentials
- **THEN** validating the config succeeds, the router builds, and no CORS handling is installed

### Requirement: CSRF only when enabled

The router SHALL check CSRF tokens only when its settings enable CSRF. With CSRF enabled, the router's build SHALL fail, with an error matching an exported sentinel, when the cookie's SameSite mode is not `default`, `lax`, `strict` or `none`, or when SameSite `none` is paired with a cookie the config doesn't mark Secure. With CSRF disabled, the router's CSRF settings SHALL NOT be checked.

#### Scenario: A state-changing request without a token
- **WHEN** CSRF is enabled and a POST request arrives without a token or a Sec-Fetch-Site header
- **THEN** the request is rejected with a 400 problem-details response and the handler doesn't run

#### Scenario: A state-changing request with a wrong token
- **WHEN** CSRF is enabled and a POST request carries a token that doesn't match its cookie
- **THEN** the request is rejected with a 403 problem-details response and the handler doesn't run

#### Scenario: SameSite none without Secure
- **WHEN** a router's settings enable CSRF with SameSite `none`, its config leaves `csrf.cookie_secure` unset, and a command builds its server
- **THEN** startup fails with an error matching the SameSite-none sentinel

#### Scenario: Disabled settings
- **WHEN** a router's settings set the SameSite mode `sideways` and leave CSRF disabled
- **THEN** the router builds and checks no CSRF tokens

### Requirement: CSRF token sources and trusted origins

With CSRF enabled, the router's build SHALL fail, with an error matching an exported sentinel, when the token lookup isn't a comma-separated list of `header`, `query`, `form` or `param` sources with names; a `cookie` source SHALL be refused, since the token would be checked against its own cookie. A trusted origin in the config that isn't `scheme://host[:port]` without a path, query or fragment SHALL make the config invalid, matching an exported sentinel, whether or not CSRF is enabled.

#### Scenario: A path parameter token lookup
- **WHEN** a router's settings enable CSRF with the token lookup `param:csrf`
- **THEN** the router builds

#### Scenario: A malformed trusted origin
- **WHEN** a config lists the CSRF trusted origin `app.example.com`, `https://app.example.com/path` or `*`
- **THEN** validating it fails with an error matching the invalid-origin sentinel under `csrf.trusted_origins`

#### Scenario: A malformed token lookup
- **WHEN** a router's settings enable CSRF with the token lookup `cookie:_csrf`, and a command builds its server
- **THEN** startup fails with an error matching the token-lookup sentinel

### Requirement: A server declared with its routes

Under fx, one declaration SHALL provide the httpserver server of a given name, serving a router built from that declaration's spec and handlers. The server SHALL run, take middleware and be injected through httpserver under the same name, and SHALL be built only where httpserver would build it. The handlers SHALL be built for that server alone and SHALL NOT be injectable elsewhere. An invalid name, or a constructor not returning the spec, SHALL fail startup, matching an exported sentinel.

#### Scenario: Run through httpserver
- **WHEN** an app declares a router server `api` with a handler serving `GET /ping`, and a command opts in to running `api` through httpserver
- **THEN** a `GET /ping` to the bound address reaches the handler

#### Scenario: Not built where not used
- **WHEN** a command neither runs nor injects the server `api`
- **THEN** neither the spec constructor nor any handler constructor of `api` is called

#### Scenario: httpserver middleware applies
- **WHEN** httpserver middleware is provided for `api`
- **THEN** every request to `api` passes through it before reaching the router

#### Scenario: A name declared twice
- **WHEN** an app declares a router server `api` and also provides an httpserver server `api`
- **THEN** startup fails

#### Scenario: An invalid name
- **WHEN** an app declares a router server named `api:v1`
- **THEN** startup fails with an error matching the invalid-name sentinel

#### Scenario: A name with a capital or a dot
- **WHEN** an app declares a router server named `API` or `api.v1`, since a name holds only lowercase letters, digits, `-` and `_`
- **THEN** startup fails with an error matching the invalid-name sentinel

#### Scenario: A constructor returning the config
- **WHEN** an app declares a router server `api` whose constructor returns the router's config rather than its spec
- **THEN** startup fails with an error matching the invalid-build sentinel, naming `api`

#### Scenario: A handler type used by two servers
- **WHEN** the same handler constructor is listed for servers `api` and `admin`
- **THEN** each server gets its own instance

### Requirement: Routers without fx

A router SHALL be buildable without fx from a spec, handlers and an optional name, through a Provider that validates the spec it's handed, its config and the router's own settings, and fails on an invalid one; the server settings the router's settings embed SHALL be checked by httpserver's Provider when it builds the server. A router built with a name SHALL put it on its log records as `server`; one built without SHALL add nothing.

#### Scenario: Standalone
- **WHEN** a router is built from a valid spec and a handler serving `GET /ping`, and served with net/http's test server
- **THEN** `GET /ping` reaches the handler

#### Scenario: An invalid config handed to the Provider
- **WHEN** the Provider is handed a spec whose config enables CORS without any allowed origin
- **THEN** it fails with an error matching the missing-origins sentinel under `cors.allow_origins`

#### Scenario: An invalid setting handed to the Provider
- **WHEN** the Provider is handed a spec whose settings set a negative body limit
- **THEN** it fails with an error naming `Settings.BodyLimit`

### Requirement: The body limit is a size

A router's body limit SHALL be a byte size in its settings, and a request body longer than it SHALL be rejected with a 413, however few bytes over.

#### Scenario: A body limit with a unit

- **GIVEN** a router whose settings set a body limit of 2 KiB
- **WHEN** a client posts a body of 2048 bytes, and then one of 2049 bytes
- **THEN** the first reaches the handler, and the second is rejected with a 413

## ADDED Requirements

### Requirement: A router's contract and tuning are developer settings

A router's settings SHALL hold its server's settings, its body limit and context timeout, CORS's allowed methods and headers, credentials, exposed headers and max age, and every CSRF setting but the cookie's domain and Secure flag and the trusted origins. Those three, CORS's switch and its origins SHALL stay operator config, and operator config SHALL hold no setting.

#### Scenario: The CSRF token under the developer's key
- **GIVEN** a router whose settings enable CSRF with the context key `token`
- **WHEN** a handler serves a GET request
- **THEN** it reads the request's CSRF token under `token`

#### Scenario: The server's settings ride along
- **WHEN** a router is built from settings that set its server's write timeout to 1s
- **THEN** its server serves with a 1s write timeout

#### Scenario: Not operator config
- **WHEN** the config file sets `body_limit`, `cors.allow_credentials`, `csrf.enabled` or `csrf.context_key` in a router's section
- **THEN** loading the config fails naming the key as unknown
