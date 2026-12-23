# Design

## Context

httprouter gives each handler its own `*echo.Group` in `Register`. Middleware a handler adds with `g.Use`, or per route,
runs on that handler's routes only, and there's no app-wide Echo chain: that stays parked. httprouter builds Echo with
`NoGroupAutoRegister404Routes`, so a group's middleware never runs on a 404. httpratelimit already follows this shape:
a handler takes a named limiter in its constructor and attaches it in `Register`. httprouter renders any error a handler
or middleware returns through httpproblem. That includes an error's own status, title and detail, and since httpproblem
0.4.0 its `Headerer` headers, which is how `WWW-Authenticate` and `Retry-After` reach the client. crypt already pins
`github.com/lestrrat-go/jwx/v3`, and it verifies its tokens with `jws.Verify` and a key provider, then validates the
claims.

httpopenapi records routes registered through its recording `Group`, which only httpopenapi can construct, over
httprouter routers. `RouteOption` and `GroupOption` have unexported methods, so only httpopenapi can implement them.
Security schemes are listed as "not documented yet", left for an auth module to plug into.

An earlier private middleware (Echo v4, specific to its services) is the prior art. It verifies JWTs against a JWKS it
fetches through its own cache, checks API keys by calling the auth service, which stores argon2id hashes and filters
candidates by a stored 4-character prefix, and puts a fixed `Principal` on the context. See proposal.md for why a
shared module replaces it.

## Goals / Non-Goals

**Goals:**

- One request costs at most one consumer lookup, or one signature check and one JSON decode (microseconds), plus
  parsing.
- The consumer's own principal type, read back type-safely, with no conversion in httpauth.
- Refusals that reveal nothing about which check failed, and infrastructure failures that never look like refusals.
- One declaration that both guards a route and documents it, and a document that says exactly what the guards accept.

**Non-Goals:**

- Authorisation: scopes, roles and tenant membership are fields on `T` that handlers check.
- Caching lookups: the consumer wraps its lookup (with `cache.Remember`, say) and owns the revocation lag.
- Issuing JWTs or serving a JWKS, and opaque-token introspection. A consumer can write its own `Authenticator` for
  introspection.
- Credentials outside `Authorization: Bearer`: cookies, query parameters, `X-API-Key`, Basic.
- Metrics and span attributes. These are a follow-up, once a consumer says what it would alert on.
- gRPC. The authenticators take a token and a context, not a request, so an interceptor can follow.
- A consumer-facing double such as an in-process issuer. Handler tests put a value on the context with `NewContext`.

## Decisions

### 1. A guard is handler-attached Echo middleware over the consumer's type

`httpauth.Required(auths...)` and `httpauth.Optional(auths...)` return a `*Guard[T]`. A handler builds the guard in its
constructor and attaches `guard.Middleware()` in `Register`, per route or with `g.Use`, as it attaches a limiter. The
value an authenticator returns goes on the request's context under a key type parameterised by `T` (`contextKey[T]`), so
two principal types in one app never collide. `FromContext[T](ctx) (T, bool)` reads it back, and `NewContext[T]`
writes it for handler tests and for non-Echo callers.

The guard reads only `Authorization`. Its scheme is matched case-insensitively (RFC 7235). A header with another scheme
counts as no token, so an optional guard lets a `Basic` request through without a value. A bare `Bearer`, with or
without trailing whitespace, counts as an invalid token, not a missing one: net/textproto trims the trailing space
from `Bearer `, and either way the client attempted a token.

Alternatives considered:

- A fixed `Principal` struct, as the earlier middleware had. Rejected: every app has its own identity shape.
- An app-wide middleware in httprouter. Rejected: still parked, and the route should pick its guard, as it picks its
  limiter.

### 2. Authenticators recognise tokens by shape; the first match decides

```go
type Authenticator[T any] interface {
	Matches(token string) bool
	Authenticate(ctx context.Context, token string) (T, error)
	SecurityScheme() (name string, scheme json.RawMessage)
}
```

A guard over several authenticators gives the token to the first, in the order given, whose `Matches` accepts it.
`Matches` is cheap and does no I/O.

- **Key authenticator:** matches exactly `<prefix>_` followed by 36 base62 characters. A key's body has no underscore,
  so prefixes such as `acme` and `acme_pat` can't overlap.
- **JWT verifier:** matches a token with exactly two dots whose payload, decoded without verifying, has an `iss` equal to
  its configured issuer. That `iss` only picks the verifier; the token is then verified in full against that issuer's
  keys and claims. This lets one guard take two issuers, such as user tokens and service tokens, or an old and a new
  identity provider during a move.
- **No match:** a token no authenticator matches is invalid, including a JWT from an issuer the guard doesn't list.

`SecurityScheme` lets the guard describe itself to httpopenapi (Decision 9). A consumer's own authenticator, such as
introspection, implements the same interface.

Alternatives considered:

- Try each authenticator until one succeeds. Rejected: it multiplies the work on every invalid token, and an
  authenticator's infrastructure failure would be masked by the next one's refusal.
- Match JWTs on shape alone. Rejected: the first verifier would take every JWT, so a guard's second issuer could never
  verify.
- Route by `kid`. Rejected: key IDs aren't unique across issuers, and an unknown `kid` would have no issuer to refresh.

### 3. Refusals versus failures

| Outcome | Error the guard returns | Rendered as |
|---|---|---|
| No bearer token, required guard | `*UnauthenticatedError` wrapping `ErrMissingToken` | 401, `WWW-Authenticate: Bearer` |
| No bearer token, optional guard | none; the request continues without a value | handler's response |
| Unmatched, malformed, bad checksum, bad signature, expired, unknown, revoked | `*UnauthenticatedError` wrapping `ErrInvalidToken` | 401, `WWW-Authenticate: Bearer error="invalid_token"` |
| An issuer's keys can't be fetched (Decision 8) | `*jwt.UnavailableError` wrapping `jwt.ErrUnavailable` | 503 with `Retry-After` |
| The consumer's lookup or resolver fails | the consumer's error, unchanged | its own status, or 500 |

An authenticator, a key lookup or a resolver refuses by returning an error that wraps `ErrInvalidToken`, typically on
`sql.ErrNoRows`. Every other error passes through unchanged, so a resolver can return its own 403 for a suspended
account, and a database outage renders as a 500 rather than telling the client its credential is bad. Clients drop a
token on a 401, so a 401 for an outage would sign users out. A failure never lets the request through. That's the
opposite of httpratelimit, which lets requests through when its cache fails: an unenforced limit is degraded service,
but unenforced authentication is a breach.

- **`UnauthenticatedError`:** carries no detail beyond the status's own text, and its problem never names the check that
  failed.
- **`UnavailableError`:** names the issuer in `Error()` only, for logs. Its `Detail()` is fixed and names nothing
  internal.

### 4. The access-key format

```
acme_pat_ 7Hq2...(30 base62)  0aZ9kQ
|-------| |------------------| |----|
 prefix        entropy          CRC32 (IEEE) of everything before it, base62, zero-padded to 6
```

- **Prefix:** developer wiring, validated once by `NewKeyFormat`. It's a lowercase letter followed by lowercase letters,
  digits and single underscores, ending in a letter or digit, at most 32 characters. Anything else fails with
  `ErrInvalidPrefix`.
- **Entropy:** 30 base62 characters, about 178 bits. Generation draws a uniform number below 62^30 with
  `crypto/rand.Int`, renders it with `big.Int.Text(62)` and zero-pads it. The checksum uses `hash/crc32` and the same
  rendering. Everything comes from the standard library; there's no codec of our own to get wrong.
- **Why the format:** it's GitHub's layout (`ghp_` + 30 + 6) and close to Cloudflare's (`cfut_` + 40 + checksum). A
  distinctive prefix plus a checksum lets secret scanners (GitHub's partner programme, gitleaks, betterleaks) recognise
  a leaked key with near-zero false positives, and lets the server refuse typos and garbage without a lookup.
- **What generation returns:** `Generate` returns `Key{Token, Hash, Hint}`. `Hint` is the prefix, `_...` and the
  checksum's last 4 characters. It leaks about 24 bits, leaving over 150 unknown, and tells a user which key a row is.

Alternatives considered:

- A keyed checksum (truncated HMAC) or an Ed25519 signature in place of CRC32. Rejected. Forging a CRC32
  buys an attacker one indexed lookup that finds nothing. A signing key could never retire while a long-lived key it
  signed is live, and scanners would lose offline validation. A per-IP limiter in front of the guard caps floods of
  well-formed fakes.
- An id-plus-secret layout (`prefix_<id>_<secret>`), looked up by id and compared by hash. Rejected: it's two values
  where one does, and the hint already identifies a key for display and logs.

### 5. SHA-256, looked up by hash

The key's SHA-256 is the lookup key: the consumer stores it in a unique column and its lookup is one indexed query,
`WHERE token_hash = $1`, with revocation and expiry in the same `WHERE`. The lookup is a function,
`func(ctx context.Context, h KeyHash) (T, error)`, so a service that owns the keys table passes its sqlc query and
every other service passes an RPC client to the owner. No service reads another's table, and only the hash crosses the
wire. Comparing by hash in the database leaks nothing through timing: an attacker controls the token, not its hash.

Alternatives considered:

- argon2id, as the earlier auth service used. Rejected. A slow hash protects low-entropy secrets that people choose, and
  178 random bits can't be brute-forced anyway. At password's defaults, every API request would hold 64 MiB for tens of
  milliseconds, behind the same semaphore as sign-ins, so a flood of fake keys becomes a free memory and CPU attack. A
  salted hash also can't be looked up, which forced the earlier service's prefix-candidate scan.
- HMAC-SHA256 with a pepper. Rejected: the entropy already makes a leaked table useless, and rotating the pepper would
  break the lookup, needing one query per key.

### 6. JWT verifiers are named issuers in operator config

```yaml
jwt:
  issuers:
    auth:
      jwks_url: https://auth.example.com/.well-known/jwks.json
      issuer: https://auth.example.com
      audiences: [sites-api]
      leeway: 30s
```

`httpauth/jwt.Module` provides `*Verifiers`. A handler's constructor calls `Verifiers.Verifier(name)`. Names follow the
instance-name rules and match ignoring case, since configloader lowercases map keys. An invalid name fails with
`ErrInvalidName`, an unconfigured one with `ErrUnknownIssuer`, and a call after start with `ErrStarted`. There's no
fallback default, unlike httpratelimit: an issuer has no sensible default.

- **Unused entries:** when the app starts and at least one verifier was asked for, each entry no handler asked for is
  logged at warn, as httpratelimit does. When none was, nothing is logged. A worker command that builds `*Verifiers`
  only for the readiness check would otherwise warn about every entry.
- **Required fields:** `jwks_url`, `issuer`, and at least one audience, each non-empty (`required,min=1,dive,required`),
  so an empty environment variable can't leave a blank audience. A verifier without an audience check accepts tokens the
  same provider issued for other services, the classic cross-service replay.
- **`leeway`:** zero means none, a legitimate value, so there's no `Default*` constant.
- **Shared JWKS URLs:** two entries may share a `jwks_url`, as Google's two `iss` spellings
  (`accounts.google.com`, `https://accounts.google.com`) share one JWKS. Each distinct URL is fetched once, and the
  issuers using it share the cached set.
- **Algorithms:** never configured. Only asymmetric keys (RSA, EC, OKP) are taken from a JWKS, and symmetric (`oct`)
  keys are skipped. A token's `alg` must suit its key's type, and match the key's own `alg` when the key states one.
  `none` is never accepted. This closes off algorithm confusion without an operator list that can drift from the keys.
- **Key IDs:** a token must carry a `kid`, which selects its key. A token without one is invalid and forces no refresh.
  This is jwx's default, and every mainstream provider sets `kid`.
- **Registered claims:** `iss` must equal `issuer`, `aud` must hold one of `audiences`, `exp` must be present, and `exp`
  and `nbf` must hold within `leeway`. A token without `exp` never expires, so it's refused, as RFC 8725 advises. All of
  this is checked before any consumer code runs.
- **Verification pipeline:** it follows crypt's. `jws.Verify` runs with a key provider that picks the key by `kid` from
  the issuer's current set and applies the algorithm rules, then jwx validates the claims, then the verified payload is
  decoded straight into the consumer's type. The token is never re-marshalled.
- **Scheme names:** the security scheme is `jwt.<name>`, using the config entry's lowercased name, so `Verifier("Auth")`
  and `Verifier("auth")` describe the same scheme.
- **HTTP client:** developer wiring. `AsHTTPClient`/`WithHTTPClient` supply an `*http.Client`, such as httpclient's
  instrumented one or one trusting a private CA, under an unexported name tag, as httphealth's helpers keep theirs.
  Without one, a client with a 10-second timeout fetches.

Alternatives considered:

- `golang-jwt/jwt` plus `MicahParks/keyfunc`. Rejected: crypt already pins jwx v3, and one JOSE library in the repo
  means one set of algorithm checks to trust.
- A hand-rolled JWKS fetcher on `jwk.Parse`, as the earlier middleware had. Rejected: httprc already handles caching headers and
  background refresh. Decision 8 adds only what it lacks.

### 7. Claims reach `T` through a function the consumer passes

- `jwt.Claims[T](v)` decodes the verified payload straight into `T`. This is the stateless case: `T` names the claims
  it wants with json tags.
- `jwt.Resolve(v, accounts.FromClaims)` decodes into the resolver's claims type `C` and calls it for `T`. Go infers `C`
  and `T` from the method value, so call sites carry no type arguments.
- Decoding follows crypt's rules: unknown fields are ignored and missing ones stay zero.

The resolver is a function rather than an interface because an interface fixes the method name, so one service
couldn't resolve two issuers. A function accepts any method, including one named `Resolve`. Both forms infer their
type arguments; this was checked with the repo's Go. The key authenticator has the same shape:
`httpauth.Keys(format, accounts.ByKeyHash)`. Every authenticator ends in one consumer function returning `T`.

Alternatives considered:

- An interface `T` implements, called after decoding. Rejected: httpauth builds `T` from a zero
  value, so nothing fx injects is in it. Reaching a database would need a package global (a red line) or deps carried
  on the context. Anything `T` can do without deps, its own `UnmarshalJSON` already does.
- A chain of resolvers. Rejected: a chain needs an ordering rule, and the consumer's function already calls what it
  needs, in order.

### 8. JWKS readiness: 503 and unready until the first fetch

httprc retries a fetch that failed with a connection error or a non-200 response only after `MinInterval` (15 minutes by
default). Left alone, a replica whose first fetch failed would stay unready for a quarter of an hour. `jwk.Cache` builds
its own transformer, so it has no hook for a successful fetch. So the verifiers drive httprc directly: one resource per
distinct JWKS URL, with a transformer that wraps `jwk.Transformer` to record each success and count the usable keys.

1. **Startup:** OnStart starts the httprc client under a context of the verifiers' own, which lasts until OnStop, not
   the start hook's. It adds each asked-for issuer's URL without waiting, so startup never blocks on the identity
   provider. It then forces `Refresh` itself, backing off from 1 second to 30 seconds with jitter, until the first
   success. **OnStop** cancels that context, stopping the loops and the client.
2. **After the first success,** httprc's schedule takes over: the response's caching headers, clamped between 5
   minutes and 1 hour. So a key removed from the JWKS stops verifying within an hour. The request path reads the
   current set without blocking. It never waits on readiness the way `CachedSet` does, and before the first fetch it
   answers 503 at once.
3. **Unknown key ID:** a token whose `kid` isn't in the set forces one refresh of its URL. A mutex makes it single-flight
   and limits it to once a minute per URL. The outcome of the last forced refresh is kept. If that refresh failed, the
   request gets 503, and so does every unknown `kid` for the rest of that minute, because nothing could be checked. If
   it succeeded and the `kid` is still missing, the request gets 401. Without the throttle, random `kid`s would let
   anyone hammer the identity provider.

   The mutex guards only the last refresh's time, its outcome and a done channel for the refresh in flight; it's never
   held across the fetch. The refresh runs under the verifiers' own context, never the request's, because httprc's `Refresh` returns the
   caller's context error when that context ends, though the fetch carries on. A request `select`s on the done channel and
   its own context, whichever ends first; a request whose context ends returns that error. The outcome kept is the
   fetch's own result. Otherwise a client that sends a random `kid` and disconnects would turn every unknown `kid` into
   a 503 for a minute.
4. **`Retry-After`:** whole seconds until the next fetch attempt, rounded up, and at least 1. Before the first fetch,
   that's the backoff's next try. After a failed forced refresh, it's the end of the one-minute window.
5. **Readiness:** `Verifiers.Ready` is an `httphealth.CheckFunc`-shaped `func(ctx) error`. It fails with `ErrUnavailable`,
   naming each asked-for issuer whose URL has never been fetched, and passes when none was asked for. The app wires it
   with `httphealth.ProvideCheck`, so httpauth doesn't import httphealth. Once fetched, an issuer stays ready through
   failed refreshes, keeping its last good set. Otherwise one provider blip would take every replica out of rotation at
   once while their cached keys still verify. It belongs in readiness only, never liveness: a restart doesn't fix the
   provider.
6. **Logging:** each URL keeps one record of whether it's in a run of failures. Three things feed it:
   - httprc's error sink, for scheduled fetches;
   - the error `Refresh` returns to the backoff loop;
   - the error `Refresh` returns to the unknown-kid refresh.

   httprc hands a forced refresh's error back to its caller and never to the error sink. Its backend also picks at
   random between a forced refresh and its own timer, so with the provider down at startup, the backoff loop may make
   every attempt. The first failure of a run is logged at warn, and the recovery at info, from the transformer. A fetched
   set with no asymmetric key is logged at warn, naming its issuers. All with typed attributes.

This departs from the constitution's "a finished Start means ready" for loop modules, on purpose. A provider
outage must not crash-loop new replicas, and readiness already keeps traffic away until the keys arrive. It isn't a
runner either. The refresh is a client's background work, like a pool's, and it runs only when a handler has asked for a
verifier, so a command that builds no router fetches nothing.

Alternatives considered:

- Block OnStart until the first fetch (the earlier middleware's choice, and httprc's `WithWaitReady`). Rejected: an
  identity-provider outage would stop every new replica from starting.
- `golang.org/x/sync/singleflight` for the forced refresh. Rejected: the once-a-minute throttle already needs a mutex
  and a timestamp, and the same mutex makes it single-flight.

### 9. httpopenapi: one declaration guards and documents

Echo middleware is a bare function, so httpopenapi can't see what a route's middleware does, and httpauth can't
implement `RouteOption`. httpopenapi therefore declares the interface it consumes, in types both modules already use:

```go
type Guard interface {
	Middleware() echo.MiddlewareFunc
	SecuritySchemes() map[string]json.RawMessage // OpenAPI Security Scheme Objects by component name
	Optional() bool
}

func Guarded(g Guard) GuardedOption // a RouteOption and a GroupOption, as TagsOption is
```

`*httpauth.Guard[T]` has those three methods and imports nothing of httpopenapi's; httpopenapi imports nothing of
httpauth's. JSON across the boundary follows the schema sources, which already hand httpopenapi JSON rather than
kin-openapi types. `Guarded` takes the interface, so if either side's methods drift, the consumer's build fails. httpauth's
tests assert its guard's method set against a local interface of the same shape, which catches drift on its side.

**On a group,** `doc.On(g, httpopenapi.Guarded(api))` records through an Echo subgroup, `g.Group("", api.Middleware())`,
and leaves `g` itself unchanged. As subgroup middleware, the guard runs before everything added after it:

- middleware the recording group adds with `Use`;
- middleware a nested recording group's `Group(prefix, m...)` adds, since Echo copies the subgroup's middleware first;
- the route's own middleware options.

So `requireAdmin` on a nested `/admin` group finds the principal already on the context. Middleware added to `g` with
`g.Use` before `On`, such as a per-IP limiter, runs before the guard; middleware added to `g` after `On` doesn't reach
routes recorded through the recording group. Routes registered on `g` directly aren't guarded. httprouter's
`NoGroupAutoRegister404Routes` keeps the subgroup from registering catch-all 404 routes, so unmatched paths still get
404, not 401. Several `Guarded` options on one `On` run in the order given.

**On a route,** `Guarded` adds the guard's middleware where it stands among the route's options, so
`httpopenapi.Middleware(perIP), httpopenapi.Guarded(api), httpopenapi.Middleware(perUser)` runs in that order.

**In the document:**

- `components.securitySchemes` lists each scheme. A key authenticator's is `key.<prefix>`, an HTTP bearer scheme with
  the prefix as its `bearerFormat`. A JWT verifier's is `jwt.<issuer>`, an HTTP bearer scheme with `bearerFormat: JWT`.
- **Security requirement:** every guard on a route checks the same bearer token, so a request passes only when every
  guard accepts it. The operation's `security` therefore lists one requirement for each scheme that every guard on the
  route reports (the intersection), sorted by name, plus the empty requirement last when every guard is optional.
  Combining schemes in one requirement would mean "send both", which one header can't do. One guard over keys and a
  JWT gives `[{jwt.auth: []}, {key.acme_pat: []}]`. Adding a route guard `admin` over `jwt.auth` gives
  `[{jwt.auth: []}]`. Scopes are always empty, since authorisation is out of scope.
- **Unreachable routes:** a route whose guards share no scheme, with at least one required, can accept no request.
  Recording it fails startup with `ErrUnreachableRoute`, naming the route.
- **401:** a guarded operation documents a 401 problem unless it describes its own 401. An optional guard still refuses
  invalid tokens, so it gets the 401 too.
- **Checking definitions:** each scheme definition is decoded into kin-openapi's `SecurityScheme` and checked with its
  `Validate`, since consumers' own authenticators write these by hand. A name outside OpenAPI's component-name pattern,
  a definition that isn't a JSON object, or one `Validate` rejects fails with `ErrInvalidSecurityScheme`. Two
  definitions of one name are compared as decoded values, not bytes, so key order doesn't count. Different definitions
  fail startup with `ErrSecuritySchemeClash`, naming the scheme and both routes.
- **Nil guards:** a nil guard leaves the option out, as a nil option is.

Routes guarded with plain `g.Use(guard.Middleware())` are listed without security, like every route not recorded
through the recording group.

Alternatives considered:

- A documentation-only option beside the middleware. Rejected: two declarations drift, and the document would claim
  security a route doesn't have.
- Guard middleware injected as route middleware on each recorded route. Rejected: Echo runs group middleware first, so
  a nested group's own middleware would run before the guard and find no principal.
- A cross product of each guard's alternatives. Rejected: it lists requirements that combine schemes, which no single
  bearer token can meet.
- A shared contract module for the interface. Rejected: one integration doesn't justify a module, and httpopenapi
  already owns the interfaces it consumes (`SchemaSource`).

### 10. Layout

```
http/httpauth/
  httpauth.go      package doc
  context.go       FromContext, NewContext
  guard.go         Guard, Required, Optional, Authenticator
  key.go           KeyFormat, NewKeyFormat, Key, KeyHash, Keys
  errors.go        ErrMissingToken, ErrInvalidToken, ErrInvalidPrefix, UnauthenticatedError
  jwt/
    jwt.go         package doc
    config.go      Config, IssuerConfig
    verifier.go    Verifiers, Verifier, New, Params, Claims, Resolve
    keys.go        the httprc resources, transformer, backoff and unknown-kid refresh
    module.go      Module, AsHTTPClient, WithHTTPClient
    errors.go      ErrInvalidName, ErrUnknownIssuer, ErrStarted, ErrUnavailable, UnavailableError
```

The tests serve a JWKS from an `httptest` server on 127.0.0.1:0, with keys and tokens made by jwx, and cover rotation,
unknown key IDs, failed first fetches and the backoff, with time shortened through an unexported test hook in
`export_test.go`. Config validation tests run through configvalidator.

## Risks / Trade-offs

- [A provider that rotates keys without overlap] → Tokens signed with the new key trigger the unknown-kid refresh, so
  they verify within one round trip. Tokens signed with the removed key fail at the next refresh, within an hour.
- [A consumer's lookup without a cache costs one query per request] → It's an indexed point lookup. The README shows
  wrapping it with `cache.Remember`, and that a cached key stays valid for the TTL after revocation.
- [The readiness check isn't wired] → The 503 still protects requests. The README's fx example wires the check.
- [An optional guard lets a `Basic` request through without a value] → Handlers on optional routes already handle a
  missing value; the README says another scheme counts as no token.
- [A JWKS holding only symmetric keys verifies nothing] → Logged at warn when fetched, naming the issuers, so the
  operator sees why every token is refused.
- [Matching a JWT decodes its payload twice: once unverified for `iss`, once verified] → Microseconds, and only for
  tokens with two dots. It's what lets one guard take several issuers.
- [Middleware added to `g` after `doc.On` misses the guarded routes] → The httpopenapi README says to add Echo group
  middleware before `On`, or through the recording group's `Use`.

## Migration Plan

One PR, two modules. `http/httpauth` is new, at 0.1.0. `http/httpopenapi` gets a minor bump. Neither imports the other,
so there's no release order. Merging publishes both.

Services with their own middleware keep it; moving them is a change in those services, not here.

Rationale to roll into `docs/auth.md` at archive: Decisions 2 (matching by shape and issuer), 3 (refusals versus
failures), 4 and 5 (the key format, SHA-256, and why not argon2 or a signed checksum), 7 (resolvers as functions), 8
(readiness instead of a blocking start) and 9 (the httpopenapi guard contract and why requirements intersect).

## Implementation notes

Choices the decisions above left open, made while implementing:

1. httprc's error sink doesn't say which URL failed. Each source fetches through a small HTTP client of its own that
   tags network failures and turns a response other than 200 into an error, and the transformer tags parse failures,
   so a failure is recorded against its URL. A side effect: after an error response, httprc retries after its 5-minute
   minimum interval rather than following that response's caching headers.
2. Each httprc resource is added with its first scheduled fetch pushed out, so the backoff loop makes the first fetch
   alone; otherwise every JWKS was fetched twice at startup.
3. JWKS keys whose `use` is anything but `sig` are skipped, as jwx does for key sets.
4. A `kid` the JWKS holds only for a symmetric or non-signing key is refused without a refresh. Only a `kid` missing
   from the JWKS forces one.
5. Claims that don't decode into the consumer's type are a refusal, 401, not a failure.
6. Once the verifiers stop, no refresh starts, so an unknown `kid` gets 503 rather than racing the shutdown.
7. `UnavailableError` exports `Issuer` and `RetryAfter`, as httpratelimit's `LimitedError` exports its fields.
   `UnauthenticatedError`'s missing-or-invalid flag stays unexported; its zero value is the missing-token refusal.
8. jwx's default validators also refuse an `iat` further in the future than the leeway. The README, the
   `IssuerConfig.Leeway` godoc and `Resolve`'s godoc say so.
9. The JWKS fetch carries one `//nolint:gosec` (G704, SSRF): the URL comes from operator config.

## Review fixes

The proposal review's 24 findings are folded into the decisions above: stacked guards intersect their schemes and a
route no token can pass fails startup (Decision 9), JWT verifiers match by issuer (Decision 2), a group guard records
through an Echo subgroup (Decision 9), and the unknown-`kid` refresh keeps its outcome for the window and runs under the
verifiers' context (Decision 8).

Round 1 of the implementation review, nits only:

1. The `Guard` interface's godoc and httpopenapi's README say a guard checks the bearer credential a request sends,
   which is why stacked guards document only the schemes they share. A guard reading another header, such as
   `X-Api-Key`, doesn't fit.
2. The httpauth README and godoc say `iat` is checked within the leeway (implementation note 8).

Considered in that review and left as they are:

- A group guard on an Echo instance that registers catch-all 404 routes would answer 401 for unmatched paths.
  httpopenapi documents only httprouter routers, which register none, and a test covers it.
- Two issuer entries with one `iss` in one guard: the first matches every token. One entry listing several audiences
  covers that case.
- A token signed with a key published less than a minute after a successful unknown-`kid` refresh gets 401 until the
  window ends. Providers publish keys before signing with them, and the spec gives 401 here.
- The fx name `httpauth/jwt` matches the `http/` modules' subpackages (`httpnegotiation/protobuf` and its siblings),
  though the `llm` subpackages use their full repo path.
- Two issuer names differing only in case collapse into one: configloader lowercases map keys, so only a hand-built
  `Config` can hold both.

## Outcome

Shipped as one pull request carrying this archive: http/httpauth 0.1.0 and http/httpopenapi 0.2.0. Decisions 2, 3, 4,
5, 7, 8 and 9 are rolled into the new `docs/auth.md`, linked from the root README. Follow-ups, none started: a gRPC
interceptor over the authenticators, metrics and span attributes once a consumer says what it would alert on,
credentials outside the Authorization header, a consumer-facing in-process issuer double, and a check against a real
provider's JWKS, since every test serves its own.
