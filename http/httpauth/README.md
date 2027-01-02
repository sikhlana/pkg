# http/httpauth

Bearer-token authentication for [http/httprouter](../httprouter/README.md) routes: a handler builds a guard over its authenticators in its constructor and attaches the guard's Echo middleware to the routes it protects, and the value the authenticator that took the token returns, of the app's own principal type, reaches the handler through the request's context. Access keys the service issues are generated and checked by the root package; JWTs from an identity provider code declares and the operator configures are checked by the jwt subpackage.

## Configuration

The root package has no config: a key format's prefix is developer wiring. The jwt subpackage's issuers are declared in code with DeclareIssuer, each with its leeway, and its Config is the jwt section of the app's config, holding each declared issuer's entry, which configloader validates when it loads it:

| Field | Type | Description |
|-------|------|-------------|
| issuers | map of IssuerConfig | An entry for each declared issuer, under its declared name, matched exactly. An entry naming no declared issuer fails startup with ErrUndeclared, naming its key, such as issuers.auht, and the declared issuers; a declared issuer without an entry fails startup with ErrUnconfiguredIssuer, naming it. Both fail every command that lists the Module, before anything starts. When at least one issuer is asked for, an entry no handler asks for is logged at warn when the app starts, naming it. |

Each IssuerConfig is one identity provider's issuer:

| Field | Type | Description |
|-------|------|-------------|
| jwks_url | string | The URL of the issuer's JWKS, required and a valid URL. Issuers may share one, as Google's two iss spellings do: it's fetched once, and they share its keys. |
| issuer | string | The iss its tokens carry, exactly, required. It also picks the verifier a guard hands a token to, so one guard can take tokens from several issuers. |
| audiences | []string | The aud values a token may carry, at least one, none empty; a token must carry one of them. Without an audience check, a token the provider issued for another service would pass. |

```yaml
jwt:
  issuers:
    auth:
      jwks_url: https://auth.example.com/.well-known/jwks.json
      issuer: https://auth.example.com
      audiences: [sites-api]
```

Upgrading to 0.3.0: authenticators come from methods, and the functions are gone: `httpauth.Keys(format, lookup)` is now `format.Keys(lookup)`, and in the jwt subpackage `jwt.Claims[T](verifier)` is `verifier.Claims[T]()` and `jwt.Resolve(verifier, resolve)` is `verifier.Resolve(resolve)`.

Upgrading to 0.2.0: code declares every issuer with `jwt.DeclareIssuer(name, jwt.IssuerSettings{...})`, and `leeway` has moved from each entry to `IssuerSettings.Leeway`. Declare each issuer the config names, and move its leeway into the declaration: an entry's `leeway` now fails startup as an unknown key unless the app allows unknown keys, and a stale environment variable such as `MY_SVC_JWT_ISSUERS_AUTH_LEEWAY` is ignored without a word, leaving the leeway at its declared value. Issuer names now match exactly and follow the name rule, lowercase letters, digits, `-` and `_`: a verifier asked for as `Auth`, or an issuer named with a dot, fails with ErrInvalidName. An entry naming no declared issuer, or a declared issuer without one, fails startup. ErrUnknownIssuer is gone: a verifier asked for under an undeclared name fails with ErrUndeclared. An app whose commands build different graphs from one config file declares, in each graph, every issuer the file names.

Algorithms are never configured: only the JWKS's RSA, EC and OKP keys verify, a token's alg must suit its key's type and match the key's own alg when it states one, and none never verifies. Symmetric keys in a JWKS are ignored.

## Exported Members

### httpauth

| Name | Description |
|------|-------------|
| Guard | Authenticates requests by their bearer token through its authenticators, as Echo middleware a handler attaches to its routes. Safe for concurrent use. Its three methods are the ones httpopenapi's Guard interface declares, so httpopenapi.Guarded takes it. |
| Required | Returns a Guard that refuses a request without a bearer token. A token goes to the first authenticator, in the order given, that matches it. |
| Optional | Returns a Guard that lets a request without a bearer token through with no value on its context, and refuses an invalid token as a required one does. |
| Guard.Middleware | Returns the Echo middleware: reads Authorization, its Bearer scheme matched ignoring case, hands the token to the first matching authenticator and puts the value it returns on the request's context. Another scheme counts as no token. An empty, unmatched or refused token gets an UnauthenticatedError matching ErrInvalidToken; any other error an authenticator returns fails the request unchanged. |
| Guard.SecuritySchemes | Returns each authenticator's OpenAPI Security Scheme Object, as JSON, by the name it's listed under. |
| Guard.Optional | Reports whether the guard lets a request without a bearer token through. |
| Authenticator | Checks bearer tokens of one kind and returns the app's value for each it accepts. KeyFormat.Keys and the jwt subpackage's verifiers are authenticators; an app's own, such as token introspection, implements the same interface. |
| Authenticator.Matches | Reports whether a token has the shape the authenticator takes. Cheap, and does no I/O. |
| Authenticator.Authenticate | Checks a token Matches accepted and returns its value. Refuses it with an error matching ErrInvalidToken; any other error fails the request unchanged. |
| Authenticator.SecurityScheme | Returns the name the authenticator's OpenAPI Security Scheme Object is listed under, and the object as JSON. |
| FromContext | Returns the value of a type a guard put on a context, and whether there is one. |
| NewContext | Returns a copy of a context carrying a value for FromContext, for handler tests and for authenticating outside Echo. Each type has its own key, so values of different types never collide. |
| KeyFormat | Generates and recognises access keys under one prefix: the prefix, an underscore, 30 random base62 characters, then the base62 CRC32 of everything before it, zero-padded to 6. |
| NewKeyFormat | Returns the KeyFormat of a prefix. Fails with ErrInvalidPrefix for a prefix that isn't a lowercase letter followed by lowercase letters, digits and single underscores, ending in a letter or a digit, at most 32 characters. |
| KeyFormat.Generate | Returns a new Key, its random part from crypto/rand. |
| Key | A generated access key. |
| Key.Token | The key itself. Show it to its owner once and never store it. |
| Key.Hash | The key's SHA-256, what the app stores and looks the key up by. |
| Key.Hint | The prefix, _... and the key's last 4 characters, such as acme_pat_...Z9kQ, for telling keys apart in a list. Leaves over 150 of the key's bits unknown. |
| KeyHash | The SHA-256 of a whole key. |
| KeyFormat.Keys | Returns an Authenticator of the format's keys over the app's lookup: matches exactly the prefix, an underscore and 36 base62 characters, refuses a bad checksum without calling the lookup, then calls the lookup with the key's KeyHash. Its security scheme is named key. followed by the prefix, such as key.acme_pat, an HTTP bearer scheme with the prefix as its bearer format. |
| UnauthenticatedError | The error a guard returns when it refuses a request. Renders through httpproblem as a 401 titled Unauthorized, with no detail and the WWW-Authenticate header from its Header. The zero value is the refusal of a request without a token. |
| UnauthenticatedError.Error | Returns why the token was refused, the message of the error that refused it, such as invalid bearer token: checksum mismatch, or ErrMissingToken's message for a missing token. For logs and traces; the problem never holds it. |
| UnauthenticatedError.Unwrap | Returns ErrInvalidToken for a refused token and ErrMissingToken for a missing one, never the error that refused it, so nothing that error carries reaches the problem. |
| UnauthenticatedError.StatusCode | Returns 401. |
| UnauthenticatedError.Title | Returns Unauthorized. |
| UnauthenticatedError.Header | Returns WWW-Authenticate: Bearer, with error="invalid_token" when a token was sent, as RFC 6750 gives it. httpproblem's writer sets it on the response, as an httpproblem.Headerer. |
| ErrMissingToken | Matches the UnauthenticatedError of a required guard's request without a bearer token. |
| ErrInvalidToken | Matches the UnauthenticatedError of a token a guard can't accept. A lookup, a resolver or an authenticator refuses a token by returning an error that matches it. |
| ErrInvalidPrefix | A key prefix NewKeyFormat refuses. Carries the prefix. |

### httpauth/jwt

| Name | Description |
|------|-------------|
| Module | Provides Verifiers through New, from Config in the graph and the issuers DeclareIssuer declares, with an optional slog.Logger and the HTTP client AsHTTPClient or WithHTTPClient supplies. While the app is built, whether or not anything asks for a verifier, it fails with ErrUndeclared for an entry naming no declared issuer and with ErrUnconfiguredIssuer for a declared issuer without an entry. |
| DeclareIssuer | Declares an issuer by name with its IssuerSettings, so the Config may hold its entry and handlers may ask for its verifier. An invalid name fails startup with ErrInvalidName, and declaring a name twice, with the same settings or not, with ErrDuplicateIssuer. |
| IssuerSettings | One issuer's developer settings, given with its declaration. Zero fields mean the defaults. |
| IssuerSettings.Leeway | How far a token's exp, nbf and iat may be off the server's clock. Zero means none; a negative leeway fails asking for the issuer's verifier, naming IssuerSettings.Leeway. |
| New | Returns the Verifiers of the declared issuers, over their entries in a Config. When the app starts, it logs at warn each issuer with an entry that no handler asked for, when at least one was asked for, and starts fetching the JWKS of each one asked for without waiting; when it stops, it stops fetching. An app that asks for no verifier fetches nothing. |
| Params | New's input: Lifecycle, Config, Declared, an optional Logger and an optional HTTPClient. |
| Params.Declared | The settings of each declared issuer, by name. Under fx, the Module fills it from DeclareIssuer. |
| Params.HTTPClient | The client the JWKS are fetched through, supplied by AsHTTPClient or WithHTTPClient under a tag of the module's own. Nil means a client with a 10-second timeout, and a client without a timeout is copied and given the same one. |
| AsHTTPClient | Annotates an http.Client, or a constructor returning one, as the client the verifiers fetch through, such as httpclient's instrumented client or one trusting a private CA. Wrap it in fx.Supply or fx.Provide. |
| WithHTTPClient | Supplies the client the verifiers fetch through. |
| Verifiers | Hands out a Verifier per declared issuer, and keeps the JWKS of every issuer asked for current. Safe for concurrent use. |
| Verifiers.Verifier | Returns the Verifier of the issuer declared under a name, matched exactly, the same one for every call with the name. Ask for it in a handler's constructor. Checks the name's form first, failing with ErrInvalidName, then fails with ErrStarted once the app has started, ErrUndeclared for a name no issuer was declared under, naming the declared ones, ErrUnconfiguredIssuer for a declared issuer without an entry, or an error naming IssuerSettings.Leeway for a negative leeway. |
| Verifiers.Ready | Fails with ErrUnavailable, naming each issuer asked for whose JWKS has never been fetched; passes when none was asked for. A fetched issuer stays ready through failed refreshes. httphealth's CheckFunc shape, for readiness only. |
| Verifier | Verifies one issuer's JWTs against the asymmetric keys of its JWKS. Safe for concurrent use. |
| Verifier.Claims | Returns an httpauth.Authenticator of the verifier's tokens that decodes each verified token's claims straight into the principal type, ignoring unknown members and leaving missing ones zero. |
| Verifier.Resolve | Returns an httpauth.Authenticator of the verifier's tokens that decodes each verified token's claims into a claims type and returns what the app's resolver function makes of them. Go infers both types from the function, so a method value needs no type arguments. A resolver refuses a token with an error matching httpauth.ErrInvalidToken; any other error fails the request unchanged. The authenticator's security scheme is jwt. followed by the issuer's declared name, such as jwt.auth, an HTTP bearer scheme in the JWT format. |
| Config | The operator config; see Configuration. |
| IssuerConfig | One issuer; see Configuration. |
| UnavailableError | The error a verifier returns for a token it can't check because its issuer's keys can't be fetched. Matches ErrUnavailable and renders through httpproblem as a 503, with a detail naming nothing internal and Retry-After from its Header. Never a refusal, so a client keeps its token. |
| UnavailableError.Issuer | The issuer's declared name. Only Error names it, for logs. |
| UnavailableError.RetryAfter | How long until the issuer's keys are fetched again. |
| UnavailableError.Error | Returns ErrUnavailable's message followed by the issuer's name. |
| UnavailableError.Unwrap | Returns ErrUnavailable. |
| UnavailableError.StatusCode | Returns 503. |
| UnavailableError.Detail | Says the credentials can't be checked right now and to retry after Retry-After. |
| UnavailableError.Header | Returns Retry-After: RetryAfter in whole seconds, rounded up, and at least 1. httpproblem's writer sets it on the response, as an httpproblem.Headerer. |
| ErrInvalidName | An issuer name, declared or asked for, that is empty or holds a character other than a lowercase letter, a digit, - or _. Carries the name. fxwiring's, so it also matches another module's invalid name. |
| ErrUndeclared | An entry in Config naming no declared issuer, naming its key and the declared issuers, or a verifier asked for under a name no issuer was declared under. fxwiring's, so it also matches another module's undeclared name. |
| ErrUnconfiguredIssuer | A declared issuer with no entry in Config. Carries the name. |
| ErrDuplicateIssuer | An issuer declared twice, whatever its settings. Fails startup. Carries the name. |
| ErrStarted | Verifiers.Verifier called once the app has started. |
| ErrUnavailable | Matches the UnavailableError of a token whose issuer's keys can't be fetched, and the error Verifiers.Ready returns while an issuer's keys have never been fetched. |

## Usage

A guard reads only the Authorization header's Bearer token. It hands the token to the first of its authenticators whose Matches accepts it, by the token's shape alone: a key authenticator matches its own prefix and length, and a JWT verifier the token's unverified iss. A token no authenticator matches is invalid. Whatever the reason a token is refused, malformed, mistyped, forged, expired, unknown or revoked, the response is the same 401 problem with WWW-Authenticate: Bearer error="invalid_token", so a client learns nothing about which check failed. A request without a token gets WWW-Authenticate: Bearer from a required guard, and reaches the handler with no value from an optional one.

The reason is for operators only, in the error's message, which httprouter records on the request's span: a wrong audience, an expired token, a key ID the JWKS lacks, or a token no authenticator takes, which is what a wrong issuer in the config gives. The module's own reasons never quote the token. A lookup's or a resolver's refusal is recorded with the message it has, so leave secrets out of it.

A header with another scheme, such as Basic, counts as no token, so an optional guard lets it through without a value. A bare Bearer counts as an invalid token, not a missing one: the client tried to send one.

When a token can't be checked, because the app's lookup fails or the JWKS can't be fetched, the request is never let through and never gets a 401, which would tell clients to drop a good token and sign users out. A lookup refuses a key by returning an error matching ErrInvalidToken; every other error renders with its own status, or as a 500.

### Access keys

A key looks like acme_pat_7Hq2nV0cBf3LkPq9Wm1sXr8YtZ4uJe2a0aZ9kQ: a prefix the developer picks, 30 random base62 characters, and a 6-character checksum. The prefix lets secret scanners such as GitHub's and gitleaks recognise a leaked key, and the checksum lets the guard refuse a mistyped key without a lookup. The app stores the key's SHA-256, never the key: 178 random bits can't be brute-forced, so a fast hash is enough, and it makes the lookup one indexed query that also checks revocation and expiry.

```sql
CREATE TABLE access_keys (
	token_hash bytea PRIMARY KEY,
	hint       text NOT NULL,
	user_id    bigint NOT NULL,
	expires_at timestamptz,
	revoked_at timestamptz
);

-- name: AccessKeyByHash :one
SELECT user_id FROM access_keys
WHERE token_hash = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now());
```

Generate a key, store its hash and hint, and show its token to its owner once:

```go
key := h.format.Generate()

if err := h.queries.CreateAccessKey(ctx, db.CreateAccessKeyParams{TokenHash: key.Hash[:], Hint: key.Hint, UserID: userID}); err != nil {
	return err
}

return c.JSON(http.StatusCreated, CreatedKey{Token: key.Token, Hint: key.Hint})
```

The lookup turns the sqlc query's sql.ErrNoRows into a refusal; any other error is a failure to check:

```go
func (a *Accounts) ByKeyHash(ctx context.Context, h httpauth.KeyHash) (Principal, error) {
	userID, err := a.queries.AccessKeyByHash(ctx, h[:])
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, fmt.Errorf("%w: %w", httpauth.ErrInvalidToken, err)
	}

	if err != nil {
		return Principal{}, fmt.Errorf("looking up access key: %w", err)
	}

	return Principal{UserID: userID}, nil
}
```

A service that doesn't own the keys table never reads it: its lookup calls the owning service, sending only the hash, and turns that service's not-found answer into the refusal.

```go
func (a *Accounts) ByKeyHash(ctx context.Context, h httpauth.KeyHash) (Principal, error) {
	res, err := a.client.LookupAccessKey(ctx, &accountsv1.LookupAccessKeyRequest{TokenHash: h[:]})
	if status.Code(err) == codes.NotFound {
		return Principal{}, fmt.Errorf("%w: %w", httpauth.ErrInvalidToken, err)
	}

	if err != nil {
		return Principal{}, fmt.Errorf("looking up access key: %w", err)
	}

	return Principal{UserID: res.GetUserId()}, nil
}
```

Without a cache, every request costs one indexed query. To save it, wrap the lookup with [cache](../../cache/README.md)'s Remember, keyed by the hash. A cached key stays valid for the cache's lifetime after it's revoked, so pick a lifetime the revocation lag can live with, or forget the key's entry when revoking it. A refusal isn't cached, since Remember stores nothing when its loader fails:

```go
func (a *Accounts) CachedByKeyHash(ctx context.Context, h httpauth.KeyHash) (Principal, error) {
	return a.cache.Remember(ctx, "access-key:"+hex.EncodeToString(h[:]), time.Minute,
		func(ctx context.Context) (Principal, error) { return a.ByKeyHash(ctx, h) })
}
```

### Reading the principal

The guard puts the value its authenticator returned on the request's context, under a key of its own type, so values of different types never collide:

```go
func (h *Sites) list(c *echo.Context) error {
	p, ok := httpauth.FromContext[Principal](c.Request().Context())
	if !ok {
		return echo.ErrUnauthorized // only behind an optional guard
	}

	return c.JSON(http.StatusOK, h.sites.ForUser(p.UserID))
}
```

Authorisation, such as scopes, roles or tenant membership, is fields on the principal that handlers check. In a handler test, put a principal on the request's context rather than sending a token:

```go
req := httptest.NewRequestWithContext(httpauth.NewContext(t.Context(), Principal{UserID: 42}), http.MethodGet, "/sites", nil)
```

### Standalone

```go
format, err := httpauth.NewKeyFormat("acme_pat")
if err != nil {
	return err
}

api := httpauth.Required(format.Keys(accounts.ByKeyHash))

e.GET("/sites", listSites, api.Middleware())
```

### With fx

A handler builds its guards in its constructor and attaches them in Register, per route or for every route with g.Use. A per-IP [httpratelimit](../httpratelimit/README.md) limiter added with g.Use before the guard runs first, so a flood of made-up keys is limited before it reaches the lookup. An optional guard lets anonymous requests through and still refuses invalid tokens:

```go
type SitesParams struct {
	fx.In

	Accounts *Accounts
	Limiters *httpratelimit.Limiters
}

func NewSites(p SitesParams) (*Sites, error) {
	format, err := httpauth.NewKeyFormat("acme_pat")
	if err != nil {
		return nil, err
	}

	perIP, err := p.Limiters.Limiter("api-per-ip")
	if err != nil {
		return nil, err
	}

	keys := format.Keys(p.Accounts.ByKeyHash)

	return &Sites{
		api:    httpauth.Required(keys),
		public: httpauth.Optional(keys),
		perIP:  perIP,
	}, nil
}

func (h *Sites) Register(g *echo.Group) {
	g.Use(h.perIP.Middleware(httpratelimit.ByClientIP))

	g.GET("/sites", h.list, h.api.Middleware())
	g.GET("/sites/featured", h.featured, h.public.Middleware())
}
```

To guard and document routes in one declaration, give the guard to [httpopenapi](../httpopenapi/README.md#security)'s Guarded instead of attaching its middleware.

### JWTs

The jwt subpackage verifies JWTs from the issuers code declares with DeclareIssuer, each configured by its entry in the Config. A handler asks for each issuer's Verifier in its constructor and turns it into an authenticator with Claims, which decodes the verified claims straight into the principal type through its json tags, or with Resolve, which decodes them into a claims type and hands them to a function of the app's, such as a method that loads the account:

```go
type UserClaims struct {
	Subject string `json:"sub"`
}

func (a *Accounts) FromClaims(ctx context.Context, c UserClaims) (Principal, error) {
	userID, err := a.queries.UserBySubject(ctx, c.Subject)
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, fmt.Errorf("%w: %w", httpauth.ErrInvalidToken, err)
	}

	if err != nil {
		return Principal{}, fmt.Errorf("loading user: %w", err)
	}

	return Principal{UserID: userID}, nil
}
```

A resolver's errors are handled as a key lookup's are: one matching httpauth.ErrInvalidToken refuses the token, and any other renders with its own status, so a suspended account can get a 403 of its own and an outage a 500. Everything about the token is checked before the resolver runs: its signature, its iss, an aud holding one of the issuer's audiences, an exp, exp and nbf within the leeway, and an iat, when present, no further in the future than the leeway, so a token issued by a provider whose clock runs ahead is refused until the server's clock catches up.

A guard hands a JWT to the verifier whose issuer matches the token's iss, read before verifying, so one guard can take user tokens and service tokens, or an old and a new identity provider during a move. A JWT from an issuer the guard doesn't list is refused:

```go
type AccountsParams struct {
	fx.In

	Verifiers *jwt.Verifiers
	Accounts  *Accounts
}

func NewAccountsHandler(p AccountsParams) (*AccountsHandler, error) {
	users, err := p.Verifiers.Verifier("auth")
	if err != nil {
		return nil, err
	}

	services, err := p.Verifiers.Verifier("services")
	if err != nil {
		return nil, err
	}

	return &AccountsHandler{api: httpauth.Required(
		users.Resolve(p.Accounts.FromClaims),
		services.Claims[Principal](),
	)}, nil
}
```

List the Module, declare each issuer with its leeway, take its Config from the app's config, and wire the readiness check:

```go
fx.Options(
	jwt.Module,
	jwt.DeclareIssuer("auth", jwt.IssuerSettings{Leeway: 30 * time.Second}),
	jwt.DeclareIssuer("services", jwt.IssuerSettings{}),
	fx.Provide(func(c AppConfig) jwt.Config { return c.JWT }),
	httphealth.ProvideCheck("jwks", func(v *jwt.Verifiers) httphealth.CheckFunc { return v.Ready }),
)
```

The leeway is the developer's because it bounds how stale an expired token may be, which is the same in every environment.

**Keys and readiness.** Startup never waits for an identity provider. When the app starts, each asked-for issuer's JWKS is fetched in the background, retried with a backoff of up to 30 seconds until the first fetch succeeds. Until then its tokens get a 503 problem with Retry-After, never a 401, and Ready fails naming the issuer, so readiness keeps traffic away. Wire Ready into readiness only, never liveness: restarting a replica doesn't bring an identity provider back. Once fetched, an issuer stays ready: a failed refresh keeps the last keys fetched, logged at warn once per run of failures and at info when fetches recover.

**Rotation.** The JWKS is refreshed as its response's caching headers say, at least hourly and at most every 5 minutes, so a key removed from it stops verifying within an hour. A token whose kid the keys don't hold forces one refresh at once, shared by every request waiting on it and at most once a minute per JWKS, so a provider that starts signing with a new key is followed within one round trip, and made-up key IDs can't make anyone hammer it. If that refresh fails, tokens with unknown key IDs get a 503 for the rest of the minute.

**What a token must carry.** A kid naming a key in the JWKS, which every mainstream provider sets: a token without one is refused and forces no refresh. And an exp: a token that never expires is refused, as RFC 8725 advises.

**The HTTP client.** Without one, the JWKS are fetched by a client with a 10-second timeout. One that sets no timeout, such as an http.Client with only a Transport, gets the same 10 seconds, since a fetch that never ended would stop the scheduled refreshes. Supply your own with WithHTTPClient, such as one trusting a private CA, or with AsHTTPClient around a constructor, such as one handing over httpclient's instrumented client:

```go
type jwksClientParams struct {
	fx.In

	Client *http.Client `name:"httpclient:client:jwks"`
}

fx.Options(
	httpclient.ProvideClient("jwks", func(c AppConfig) httpclient.Spec { return httpclient.Spec{Config: c.JWKSClient} }),
	fx.Provide(jwt.AsHTTPClient(func(p jwksClientParams) *http.Client { return p.Client })),
)
```

Built by hand, ask for every verifier before starting the lifecycle, since one asked for after it starts fails with ErrStarted:

```go
verifiers := jwt.New(jwt.Params{
	Lifecycle: lc,
	Config:    cfg,
	Declared:  map[string]jwt.IssuerSettings{"auth": {Leeway: 30 * time.Second}},
	Logger:    logger,
})

auth, err := verifiers.Verifier("auth")
if err != nil {
	return err
}

if err := lc.Start(ctx); err != nil {
	return err
}

e.GET("/me", me, httpauth.Required(auth.Claims[Principal]()).Middleware())
```
