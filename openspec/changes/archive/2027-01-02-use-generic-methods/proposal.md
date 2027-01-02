# Proposal

## Why

`cache.Remember(ctx, c, ...)` takes its cache as an argument while `c.Put(ctx, ...)` is a method, because cache's design said
that Go methods can't take type parameters. Go 1.27 lifted that, this repo was on 1.27 when cache was written, and
httppagination already had generic methods by then. The same reason was copied into `crypt` and `fxwiring`, and elsewhere
functions take a value of their own package's type with no reason given.

Every module is still below 1.0, and in this repo only `httpratelimit` calls one of the exported functions outside tests, so
settling on one shape is cheap now.

## What Changes

- The constitution gains a rule: a function that works on a value of a type its package declares is a method on that type. It
  lists what stays a function, fx helpers and constructors first among them.
- **BREAKING** 19 exported functions in seven modules become methods, and the functions are removed:

  | Module | Was | Is |
  |---|---|---|
  | cache | cache.Get[T](ctx, c, key) | c.Get[T](ctx, key) |
  | cache | cache.Many[T](ctx, c, keys) | c.Many[T](ctx, keys) |
  | cache | cache.Pull[T](ctx, c, key) | c.Pull[T](ctx, key) |
  | cache | cache.Remember(ctx, c, key, ttl, fn) | c.Remember(ctx, key, ttl, fn) |
  | cache | cache.Flexible(ctx, c, key, fresh, ttl, fn) | c.Flexible(ctx, key, fresh, ttl, fn) |
  | cache | cache.Update(ctx, c, key, fn) | c.Update(ctx, key, fn) |
  | crypt | crypt.EncryptValue(ctx, k, purpose, v) | k.EncryptValue(ctx, purpose, v) |
  | crypt | crypt.DecryptValue[T](ctx, k, purpose, value) | k.DecryptValue[T](ctx, purpose, value) |
  | crypt | crypt.SignValue(ctx, k, purpose, v, ttl) | k.SignValue(ctx, purpose, v, ttl) |
  | crypt | crypt.VerifyValue[T](ctx, k, purpose, token) | k.VerifyValue[T](ctx, purpose, token) |
  | llmclient | llmclient.Structured[T](ctx, c, req) | c.Structured[T](ctx, req) |
  | httpauth | httpauth.Keys(format, lookup) | format.Keys(lookup) |
  | httpauth/jwt | jwt.Claims[T](v) | v.Claims[T]() |
  | httpauth/jwt | jwt.Resolve(v, resolve) | v.Resolve(resolve) |
  | httppagination | httppagination.EncodeCursor(ctx, k, scope, c) | c.Encode(ctx, k, scope) |
  | httprouter/pagination | pagination.Offset(c, p, q, count, list) | p.Offset(c, q, count, list) |
  | httprouter/pagination | pagination.Simple(c, p, q, list) | p.Simple(c, q, list) |
  | httprouter/pagination | pagination.Cursor(c, p, q, fetch, key) | p.Cursor(c, q, fetch, key) |
  | queue | queue.MarshalFrame(m) | m.MarshalFrame() |

- 85 more functions move the same way with no change for a consumer: 78 unexported ones, and the seven exported ones in
  `cmd/pkg`'s and `tools/release`'s internal packages.
- Docs, READMEs and comments stop saying that methods can't take type parameters.
- Out of scope: `fxwiring`'s `Settings`, `AsSettings` and `FactoriesOf` stay functions. Only their stated reason changes.

Behaviour, errors, config and wire formats don't change.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

None. Specs hold behaviour, none names a function that moves, and none changes what it guarantees. The rule itself is a
project-wide pattern, which lives in the constitution. The change sets `skip_specs: true`.

## Impact

Exported API changes, a minor bump each: `cache`, `crypt`, `llm/llmclient`, `http/httpauth`, `http/httppagination`,
`http/httprouter` and `queue`.

Internals only, a patch each: `cmd/pkg`, `fx/fxwiring`, `amqp/amqpclient`, `amqp/amqpqueue`, `broadcast`, `cli`,
`config/configvalidator`, `http/httpbroadcast`, `http/httpclient`, `http/httphealth`, `http/httpopenapi`, `http/httpvalidation`,
`migrate`, `mysql/mysqlclient`, `postgres/postgresclient`, `redis/redisbroadcast`, `redis/redisclient`, `redis/redislock`,
`schedule`, `ssh/sshclient`, `telemetry`, `testing/dialertest` and `testing/llmclienttest`.

Internals only, never released: `tools/release`.

Internals or tests only, a minor bump each because they start requiring the new `cache`: `cache/tieredcache`,
`redis/rediscache`, `testing/cachetest` and `http/httpratelimit`. They go in a second pull request, once `cache` is released.

An app using `httpratelimit` has to upgrade it together with `cache`: a release of it from before this change calls
`cache.Update`, which the new `cache` doesn't have.

`openspec/config.yaml`, `docs/layout.md`, `docs/cache.md`, `docs/wiring.md`, `docs/rate-limiting.md` and the root README follow.
There are no new dependencies.
