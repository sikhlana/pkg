# Proposal

## Why

Services built on httprouter have no shared way to authenticate a request: each verifies its own bearer tokens, puts its
own principal on the context and invents its own access-key format, as mercator's `authmiddleware` and `apikey` packages
did. The two credentials services take, JWTs from an identity provider and access keys they issue, are solved,
well-documented problems (JWKS, RFC 6750, the prefixed and checksummed key formats GitHub and Cloudflare use), and
httpopenapi parked security schemes until an auth module existed to describe.

## What Changes

- New module `http/httpauth`: Echo middleware, a guard, that a handler attaches to its routes or its group. A guard
  reads the request's `Authorization: Bearer` token, hands it to the first of its authenticators that matches it (a key
  by its prefix and shape, a JWT by its issuer), and puts the value that authenticator returns, of the consumer's own
  type `T`, on the request's context.
  Handlers read it with `httpauth.FromContext[T]`. A required guard refuses a request without a token; an optional one
  lets it through without a value. Either refuses an invalid token.
- Refusals follow RFC 6750: a 401 problem with `WWW-Authenticate: Bearer`, and `error="invalid_token"` when a token was
  sent. Malformed, forged, expired, unknown and revoked tokens get the same response. When the server can't check a
  token, because the JWKS was never fetched or the consumer's lookup failed, the request is never let through and never
  gets a 401. It gets a 503 or the lookup's own error.
- Access keys: httpauth generates and parses keys in a prefixed, checksummed format, such as
  `acme_pat_<30 base62 characters><6-character CRC32>`, with the prefix chosen by the developer. It hashes each key
  with SHA-256. The app stores the hash and resolves it to `T` through a lookup function it passes in, typically an sqlc
  query. A token with a bad checksum is refused before the lookup runs. Key generation returns the token to show once,
  the hash to store, and a hint for display, the prefix and the checksum's last four characters, which leaves over 150
  of the key's bits unknown.
- JWTs, in the subpackage `httpauth/jwt`: issuers are named in operator config, each with a JWKS URL, the expected
  issuer and audiences, and a leeway. A JWKS is fetched and refreshed through jwx and httprc. A token whose key ID isn't
  in the set forces a refresh, at most once a minute per JWKS. Only asymmetric keys are accepted, and a token must carry
  a key ID and an expiry. Claims decode into `T`, or into a claims type the consumer's resolver function turns into `T`,
  after the registered claims are checked.
- Until an issuer's JWKS is first fetched, requests it would verify get a 503 and a readiness check the app can wire
  fails. Startup doesn't wait for the identity provider. After the first fetch, a failed refresh keeps the last good set.
- httpopenapi gains `Guarded`, a route and group option taking any value with httpauth's guard methods. It attaches the
  guard's middleware and documents the route's security schemes, its security requirement and a 401 response, so one
  declaration both protects and documents a route. Stacked guards check one bearer token, so a route documents only
  the schemes every guard accepts, and a route no token can pass fails startup. Neither module imports the other.

## Capabilities

### New Capabilities

- `httpauth`: bearer-token guards that authenticate requests through access keys and JWTs and hand the consumer's
  principal to handlers through the request context.

### Modified Capabilities

- `httpopenapi`: routes guarded through the recording group document their security schemes, security requirement and
  401 response.

## Impact

- `http/httpauth`: new module at 0.1.0.
  - The root package exposes plain functions and generic types: guards (`Required`, `Optional`), the key authenticator
    and key format, the `Authenticator` interface for consumers' own credentials, and `FromContext`/`NewContext`. It has
    no `Module`, no `Config` and no runner.
  - The subpackage `httpauth/jwt` exposes a singleton `*Verifiers` that `Module` provides (fx name `httpauth/jwt`),
    which handlers take named issuers from. It has a `Config` and no runner: the JWKS refresh is tied to the lifecycle,
    the way a client's background work is.
  - Dependencies: Echo v5 in the root package. `github.com/lestrrat-go/jwx/v3` (already used by crypt), its
    `github.com/lestrrat-go/httprc/v3`, and fx only in the subpackage. httpproblem and configvalidator only in tests:
    the errors meet httpproblem's interfaces by shape, and the tests render through its writer.
  - Adds a root README row and a `go.work` registration.
- `http/httpopenapi`: exported API grows (`Guard`, `Guarded`, `GuardedOption`, `ErrSecuritySchemeClash`,
  `ErrInvalidSecurityScheme`, `ErrUnreachableRoute`); minor bump. Its README's "Not documented yet" loses security
  schemes.
- No other module changes. httprouter is untouched: handlers already attach Echo middleware to their own groups, and
  httpproblem's `Headerer` already carries `WWW-Authenticate` and `Retry-After` onto the rendered problem.
