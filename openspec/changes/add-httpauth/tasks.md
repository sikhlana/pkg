# Tasks

One pull request, two modules (design Migration Plan). `http/httpauth` is new and starts at 0.1.0. `http/httpopenapi`
takes a minor bump. Neither imports the other, so neither waits for a release.

## 1. http/httpauth: guards and access keys

- [ ] 1.1 Create `http/httpauth/` with a `go.mod` for `go.saifmahmud.name/pkg/http/httpauth`:
  - go directive from `.go-version`;
  - requires Echo v5 at httprouter's version (v5.4.7), jwx v3 and httprc v3 at crypt's (v3.5.1, v3.0.6), fx and
    testify;
  - for tests, `http/httpproblem` v0.4.0 and `config/configvalidator` at httpratelimit's version (v0.4.0);
  - a `VERSION` of 0.1.0 and a `Makefile` including `make/module.mk`.

  Run `make gowork`. Done when `go build ./...` passes in the module and `go.work` lists it.
- [ ] 1.2 `httpauth.go`, `context.go`, `errors.go`:
  - the package doc, `FromContext[T]` and `NewContext[T]` under a key type parameterised by `T`;
  - `ErrMissingToken`, `ErrInvalidToken` and `ErrInvalidPrefix`;
  - `UnauthenticatedError`, with pointer receivers, unwrapping to its sentinel. Its `StatusCode` is 401, its `Title` the
    status text, it has no detail, and `Header` returns `WWW-Authenticate: Bearer`, adding `error="invalid_token"` for
    an invalid token (design Decision 3).

  Test "A guard puts the authenticated principal on the request's context" at the context level (round trip, another
  type absent). Done when the tests run and pass.
- [ ] 1.3 `guard.go`: the `Authenticator[T]` interface with `Matches`, `Authenticate` and `SecurityScheme`, then
  `Guard[T]`, `Required` and `Optional` (design Decisions 1–3).
  - `Guard.Middleware` reads `Authorization` with the scheme matched ignoring case. Another scheme counts as no token,
    and a bare `Bearer`, with or without trailing whitespace, counts as an invalid token. It hands the token to the first
    matching authenticator and puts the value on the request's context.
  - It returns `*UnauthenticatedError` for refusals and every other error unchanged, never letting a failed request
    through.
  - `Guard.SecuritySchemes` collects each authenticator's scheme; `Guard.Optional` reports the mode.
  - A test asserts the guard's method set against a local interface shaped like httpopenapi's `Guard` (Decision 9).

  Test through a real Echo instance with httpproblem's writer as its error handler, using a stub authenticator:
  - "A required guard refuses a request without a bearer token";
  - "An optional guard lets a request without a token through";
  - "Every invalid token gets the same refusal" (identical status, headers and body, and both spellings of an empty
    token);
  - "A token goes to the first authenticator that matches it";
  - "A failure to check a token is neither a refusal nor a pass" (a connection error renders 500, a 403 error renders
    403, an invalid-token error renders 401).

  Done when the tests run and pass.
- [ ] 1.4 `key.go`: `KeyFormat`, `NewKeyFormat` validating the prefix, and `KeyFormat.Generate` returning `Key{Token,
  Hash, Hint}` (Decision 4).
  - Generation draws below 62^30 with `crypto/rand.Int`, renders with `big.Int.Text(62)` zero-padded to 30, then appends
    the IEEE CRC32 of everything before it, base62 zero-padded to 6.
  - `KeyHash` is the SHA-256 of the whole token.
  - `Keys[T](format, lookup)` matches exactly `<prefix>_` plus 36 base62 characters, checks the checksum before calling
    the lookup, and reports `key.<prefix>` as an HTTP bearer scheme with the prefix as its format (Decisions 2, 5, 9).

  Test:
  - "Access keys are generated in a prefixed, checksummed format" (shape, checksum recomputed independently, hint, two
    keys differ);
  - "A key prefix is validated" (trailing underscore, capitals, double underscore, 33 characters, a valid prefix);
  - "A key with a bad checksum is refused without a lookup" (a lookup counting its calls);
  - "Keys are looked up by their SHA-256 hash" (the lookup receives the generated hash);
  - the overlapping-prefix scenario through a guard;
  - the key half of "A guard describes its security schemes".

  Done when the tests run and pass.
- [ ] 1.5 `http/httpauth/README.md`: title, overview, and Exported Members rows for every root-package export. Usage,
  Standalone and With fx, covering:
  - a key authenticator over an sqlc lookup that wraps `sql.ErrNoRows` in `ErrInvalidToken`;
  - generating a key and storing its hash and hint;
  - wrapping the lookup with `cache.Remember` and the revocation lag that brings;
  - a per-IP httpratelimit limiter added with `g.Use` ahead of the guard;
  - an optional guard;
  - another scheme counting as no token;
  - a lookup in a service that doesn't own the keys table going through an RPC client;
  - reading the principal in a handler, and putting one on the context in a handler test.

  Done when the README follows the constitution's section order and its tables have even columns, with no backticks in
  cells.
- [ ] 1.6 Root `README.md`: a row for `http/httpauth`, in alphabetical order. Done when it sits directly above
  `http/httpbroadcast` and the table has even columns.

## 2. http/httpauth/jwt: JWT verifiers

- [ ] 2.1 `jwt/jwt.go`, `jwt/config.go`, `jwt/errors.go`: the package doc, then `Config` with `issuers` and `IssuerConfig`
  (Decision 6):
  - `jwks_url` (required, url);
  - `issuer` (required);
  - `audiences` (`required,min=1,dive,required`);
  - `leeway` (at least 0).

  Add `ErrInvalidName`, `ErrUnknownIssuer`, `ErrStarted`, `ErrUnavailable` and `UnavailableError`. `UnavailableError`
  has pointer receivers, names the issuer in `Error()` only, has a fixed `Detail()`, `StatusCode` 503 and a
  `Retry-After` header in whole seconds, rounded up and at least 1, and unwraps to `ErrUnavailable` (Decisions 3 and 8).

  Test "The operator names each JWT issuer" through configvalidator: failures under `issuers.auth.audiences`,
  `issuers.auth.audiences[0]` for an empty audience, `issuers.auth.jwks_url` and `issuers.auth.leeway`. Done when the
  tests run and pass.
- [ ] 2.2 `jwt/keys.go`: one httprc resource per distinct JWKS URL, with a transformer wrapping `jwk.Transformer` that
  records each success and counts the usable keys (Decision 8).
  - Scheduled refreshes are clamped between 5 minutes and 1 hour.
  - The httprc client starts in OnStart under a context that lasts until OnStop. URLs are added without waiting, then a
    forced-refresh loop runs with jittered backoff from 1s to 30s until the first success. OnStop cancels the context.
  - The request path reads the current set without blocking.
  - Unknown key IDs force a refresh, at most once a minute per URL, with a mutex guarding only the timestamp, the outcome
    and a done channel the waiting requests `select` on beside their own context, keeping the last forced refresh's
    outcome for the rest of the minute. The refresh runs under the verifiers' context; a request stops waiting when its
    own context ends, and the outcome kept is the fetch's own result.
  - The last good set is kept through failures.
  - One per-URL failure-run record is fed by httprc's error sink and by the errors `Refresh` returns to the backoff loop
    and the unknown-kid refresh. The first failure of a run is logged at warn, and the recovery at info. A set with no
    asymmetric key is logged at warn, naming its issuers.
  - Timings are shortened in tests through an unexported hook in `export_test.go`.

  Test against an `httptest` JWKS server on 127.0.0.1:0:
  - "An issuer is unavailable until its keys are first fetched" (refused connections at start, `Retry-After` of at
    least 1, recovery within the backoff cap, one warn per run of failures);
  - "A fetched issuer survives failed refreshes and stays current" (a failing refresh keeps the set and readiness; a
    removed key stops verifying after the shortened maximum interval);
  - "An unknown key ID refreshes the issuer's keys at most once a minute" (a rotated key fetched once; made-up key IDs
    within the window cause no fetch; a failed refresh answering 503 for the rest of the window; a request cancelled
    mid-refresh not recorded as a failure; concurrent misses sharing one fetch, under the race detector; a failed forced
    refresh logged at warn);
  - two issuers sharing one URL fetch it once.

  Done when the tests run and pass.
- [ ] 2.3 `jwt/verifier.go`: `Verifiers`, `Params` (Lifecycle, Config, optional Logger, optional HTTP client), `New`,
  and `Verifiers.Verifier(name)`.
  - Names match ignoring case and fail with `ErrInvalidName`, `ErrUnknownIssuer` or `ErrStarted`.
  - An OnStart hook warns for each entry no handler asked for, only when at least one was asked for.
  - `Verifiers.Ready` fails with `ErrUnavailable` naming each asked-for issuer never fetched, and passes when none was
    asked for.

  Then `Claims[T]` and `Resolve`:
  - `Matches` reads the unverified payload's `iss` and compares it with the issuer's;
  - verification follows crypt's pipeline, `jws.Verify` with a key provider: it requires a `kid` (none means invalid, with
    no refresh), takes only asymmetric keys, requires the `alg` to suit the key's type and match its own `alg`, and
    refuses `none`;
  - jwx then validates `iss`, `aud`, a required `exp` and `nbf` within `leeway`;
  - the verified payload decodes straight into the target, ignoring unknown members;
  - resolver errors are handled as lookup errors are;
  - the scheme is `jwt.<lowercased entry name>`, a bearer scheme with the `JWT` format.

  Test, with keys and tokens made by jwx:
  - "A JWT verifies only against an asymmetric key from its issuer's JWKS" (HS256 signed with the RSA public key's
    bytes, `none`, a valid ES256, no `kid`);
  - "A JWT's registered claims are checked before consumer code runs" (wrong audience with the resolver not called,
    leeway either side, no `exp`);
  - "Claims reach the consumer's type directly or through its resolver";
  - two issuers on one guard, and an unlisted issuer;
  - the JWT half of "A guard describes its security schemes", including `Auth` and `auth` sharing one scheme;
  - the unused-entry warning, its absence when nothing was asked for, and the unknown-issuer failure.

  Done when the tests run and pass.
- [ ] 2.4 `jwt/module.go`: `Module` (fx name `httpauth/jwt`) providing `*Verifiers`, and `AsHTTPClient`/`WithHTTPClient`
  under an unexported name tag, with a 10-second-timeout client when none is supplied. Test the real Module under
  `fxtest.New`, supplying the Config and the test server's client, through a handler constructor that asks for a
  verifier and guards a route with it and a key authenticator. Cover "Keys and JWTs on one route" with both real
  authenticators. Done when the test runs and passes.
- [ ] 2.5 `http/httpauth/README.md`: the Configuration section for the jwt Config, Exported Members rows for every
  `httpauth/jwt` export, and Usage covering:
  - a verifier taken in a handler constructor;
  - `Claims` and a resolver method;
  - a guard over two issuers;
  - wiring `Verifiers.Ready` with `httphealth.ProvideCheck`, in readiness only;
  - the 503 while keys are unfetched;
  - the hourly bound on removed keys;
  - the required `kid` and `exp`;
  - supplying an HTTP client.

  Done when the tables have even columns and the jwt section follows the root package's.

## 3. http/httpopenapi: Guarded

- [ ] 3.1 `guard.go`, `errors.go`: the `Guard` interface, `Guarded` and `GuardedOption`, implementing `applyRoute` and
  `applyGroup` (Decision 9).
  - `Document.On` given guards records through an Echo subgroup of `g` carrying each guard's middleware in order, and
    keeps the guards on the recording `Group` for the document. `Use` and `Group` go through that subgroup, so they run
    after the guards, and nested recording groups inherit the guards.
  - A route's `Guarded` adds its middleware where it stands among the route's middleware options.
  - A nil guard is left out.
  - Add `ErrSecuritySchemeClash`, `ErrInvalidSecurityScheme` and `ErrUnreachableRoute`.

  Test "One option guards a recording group and documents it" and "One option guards a route and documents it" through
  an httprouter router, using a guard type of the test's own:
  - a guarded group and a nested group;
  - the Echo group unchanged;
  - a nested group's middleware seeing the principal;
  - `Use` running after the guard;
  - order among a route's middleware;
  - unmatched paths staying 404;
  - a nil guard.

  Done when the tests run and pass.
- [ ] 3.2 `document.go`:
  - decode each guarded route's scheme definitions into kin-openapi's `SecurityScheme` and check them with `Validate`;
    a name outside `^[a-zA-Z0-9.\-_]+$`, a non-object definition or an invalid scheme fails with
    `ErrInvalidSecurityScheme`;
  - list the schemes in `components.securitySchemes`, comparing definitions as decoded values, so a real difference fails
    with `ErrSecuritySchemeClash` naming both routes;
  - set the operation's `security` to one requirement per scheme in the intersection of its guards' schemes, sorted by
    name, then `{}` when every guard is optional; an empty intersection with a required guard fails with
    `ErrUnreachableRoute`;
  - add a 401 problem response unless the route describes its own.

  Test:
  - "A guarded operation documents its security" (two schemes in sorted order, optional, group plus route, middleware
    added with `Use` undocumented, identical bytes from two builds);
  - "A route no request can pass fails startup";
  - "A guarded operation documents its 401" (an optional guard, the route's own 401);
  - "A malformed security scheme fails startup" (bad name, not an object, not a valid scheme);
  - "Two definitions of one scheme fail startup" (a real difference, and member order not clashing).

  Done when the tests run and pass and the existing document tests still pass.
- [ ] 3.3 `http/httpopenapi/README.md`:
  - Exported Members rows for `Guard`, `Guard.Middleware`, `Guard.SecuritySchemes`, `Guard.Optional`, `Guarded`,
    `GuardedOption`, `ErrSecuritySchemeClash`, `ErrInvalidSecurityScheme` and `ErrUnreachableRoute`;
  - a Security subsection under Usage showing an httpauth guard on a group and on a route, the order rules (Echo group
    middleware added before `On` runs first; middleware added after `On` misses guarded routes), why stacked guards
    document only the schemes they share, and the `Use` caveat;
  - security schemes removed from "Not documented yet".

  Done when the tables have even columns.
- [ ] 3.4 Bump `http/httpopenapi/VERSION` from 0.1.0 to 0.2.0 (minor: new exports). Done when the file reads 0.2.0.

## 4. Verification

- [ ] 4.1 Verification on `http/httpauth`: `make -C http/httpauth fix`, `make -C http/httpauth lint`,
  `make -C http/httpauth test` (race) and `make -C http/httpauth vulncheck`. Done when all four pass.
- [ ] 4.2 Verification on `http/httpopenapi`: `make -C http/httpopenapi fix`, `make -C http/httpopenapi lint`,
  `make -C http/httpopenapi test` (race) and `make -C http/httpopenapi vulncheck`. Done when all four pass.
- [ ] 4.3 `make sweep` across every module. If it fails, fix and repeat 4.1 to 4.3 until it passes.

## Workflow follow-up

- Review the proposal with `/openspec-review-proposal` before committing it.
- At archive, record in design.md what actually happened, and roll Decisions 2, 3, 4, 5, 7, 8 and 9 into `docs/auth.md`,
  linked from the root README's docs list.
