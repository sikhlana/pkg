# vanity-imports Specification

## Purpose

Lets the go command and pkg.go.dev resolve import paths under `go.saifmahmud.name/pkg` to the git repository that holds the modules, so modules can carry a path that outlives any one code host.

## Requirements

### Requirement: go-get requests receive the repository's go-import tag

A request for `/pkg`, or any path below it, whose query holds `go-get=1` SHALL get status 200 and an HTML document whose head holds exactly one `go-import` meta tag with content `go.saifmahmud.name/pkg git https://github.com/sikhlana/pkg` and no `go-source` meta tag, whatever the request's `Host` header says.

#### Scenario: Repository root
- **WHEN** a client requests `https://go.saifmahmud.name/pkg?go-get=1`
- **THEN** the response is 200 HTML with `<meta name="go-import" content="go.saifmahmud.name/pkg git https://github.com/sikhlana/pkg">`

#### Scenario: Nested module and package paths
- **WHEN** a client requests `https://go.saifmahmud.name/pkg/http/httpserver?go-get=1` or `https://go.saifmahmud.name/pkg/telemetry/trace/otlpgrpc?go-get=1`
- **THEN** each response carries the same tag

#### Scenario: Other query parameters alongside go-get
- **WHEN** a client requests `https://go.saifmahmud.name/pkg/log?x=1&go-get=1`
- **THEN** the response carries the same tag

#### Scenario: Resolvable by the go command
- **WHEN** the go command resolves `go.saifmahmud.name/pkg/kernel` at a version tagged `kernel/v<version>`
- **THEN** it fetches the module from the `kernel` directory of `https://github.com/sikhlana/pkg`

### Requirement: Browsers are redirected to pkg.go.dev

A request for `/pkg` or a path below it whose query doesn't hold `go-get=1` SHALL get 302 with `Location: https://pkg.go.dev/go.saifmahmud.name<path>`, where `<path>` is the request path as sent, still percent-encoded. The query string SHALL NOT be carried over, and no part of the request SHALL add or split response headers.

#### Scenario: Package page
- **WHEN** a browser requests `https://go.saifmahmud.name/pkg/http/httpserver`
- **THEN** the response is 302 to `https://pkg.go.dev/go.saifmahmud.name/pkg/http/httpserver`

#### Scenario: Percent-encoded path
- **WHEN** a browser requests `https://go.saifmahmud.name/pkg/a%20b`
- **THEN** the response is 302 to `https://pkg.go.dev/go.saifmahmud.name/pkg/a%20b`, with `%20` intact

#### Scenario: Encoded CR/LF in the path
- **WHEN** a client requests `https://go.saifmahmud.name/pkg/%0d%0aSet-Cookie:%20x=1`
- **THEN** the response has a single Location header, `https://pkg.go.dev/go.saifmahmud.name/pkg/%0d%0aSet-Cookie:%20x=1`, with the CR/LF still encoded, and no Set-Cookie header

#### Scenario: Look-alike query parameter
- **WHEN** a browser requests `https://go.saifmahmud.name/pkg/log?go-get=10`
- **THEN** the response is 302 to `https://pkg.go.dev/go.saifmahmud.name/pkg/log`

### Requirement: Paths outside the repository are not found

A request whose path is neither `/pkg` nor below `/pkg/` SHALL get 404, with or without `go-get=1`. Let's Encrypt's HTTP-01 challenge path SHALL keep working, so the certificate renews.

#### Scenario: Another repository name
- **WHEN** a client requests `https://go.saifmahmud.name/other/thing?go-get=1`
- **THEN** the response is 404 and carries no `go-import` tag

#### Scenario: Look-alike prefix
- **WHEN** a client requests `https://go.saifmahmud.name/pkgs?go-get=1`
- **THEN** the response is 404

#### Scenario: Root
- **WHEN** a client requests `https://go.saifmahmud.name/`
- **THEN** the response is 404

### Requirement: Import paths are served over HTTPS only

The host SHALL serve these responses over HTTPS with a certificate valid for `go.saifmahmud.name`, and SHALL redirect plain HTTP requests to HTTPS.

#### Scenario: Plain HTTP
- **WHEN** a client requests `http://go.saifmahmud.name/pkg?go-get=1`
- **THEN** it's redirected to `https://go.saifmahmud.name/pkg?go-get=1`
