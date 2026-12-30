# password

Hashes passwords with argon2id into PHC strings that carry their own parameters, verifies them, and reports when a hash should be redone under the current parameters, so the cost of cracking rises with hardware without forcing resets.

## Configuration

The Config holds the memory each hash uses and the concurrency cap, which follow the replica's memory limit. configloader validates it when it loads it. Each unset field means its default.

| Field | Type | Description |
|-------|------|-------------|
| memory | configsize.Bytes | Memory each hash uses, a size such as 64MiB or 67108864, where MB is 10^6 bytes and MiB 2^20, rounded down to whole KiB: 8 MiB to 1 GiB. Defaults to 64 MiB. |
| max_concurrent | int | Hashes and verifications running at once; further calls wait. Defaults to GOMAXPROCS at startup, which follows CPUs, not memory: on a large node, or without a CPU limit, set it against the memory limit (see below). |

The iterations and lanes are the developer's Settings, the same in every environment, since raising them is a code change that spreads by rehashing at sign-in. Unset, they're 3 iterations and 4 lanes. The defaults are RFC 9106's recommendation for when memory is constrained. Memory outside 8 MiB to 1 GiB (8MB, 8,000,000 bytes, is too little), or a negative memory or max_concurrent, fails startup, reported under its key; more than 16 iterations, more than 255 lanes, or a negative value of either fails building the Hasher, naming its field path, such as Settings.Parallelism.

```yaml
password:
  memory: 64MiB
  max_concurrent: 8
```

Upgrading to 0.3.0: `iterations` and `parallelism` are no longer operator config. Set them in code, in `password.Settings` through `password.WithSettings`, or leave them unset for the defaults. Remove them from the config file, where they fail startup as unknown keys unless the app allows unknown keys, and from the environment, such as `MY_SVC_PASSWORD_ITERATIONS`: a stale variable is ignored without a word. New now takes the Config and the Settings and returns an error, in place of Params.

Upgrading to 0.2.0: `memory_bytes` is now `memory`, and takes a size such as 64MiB as well as a number of bytes. Rename the key in the config file, where the old one fails startup unless the app allows unknown keys, and its environment variable, such as `MY_SVC_PASSWORD_MEMORY_BYTES` to `MY_SVC_PASSWORD_MEMORY`: a stale variable is ignored without a word, so memory reverts to 64 MiB and hashes made under another value report that they need rehashing.

### Sizing memory with max_concurrent

The default cap follows CPUs, not memory: a 64-core node with no CPU limit allows 64 hashes at once, 4 GiB at the default memory, and a 1 GiB memory limit gets the replica killed in a burst. Set max_concurrent explicitly there.

The running hashes hold max_concurrent times the memory: 512 MiB for 64 MiB and a cap of 8. A replica needs more than that, because a finished hash's memory stays until the garbage collector next runs. In that example, a queue of 20 sign-ins peaked at about 1 GiB, one of 100 at up to 1.3 GiB, and one of 200 at a single iteration each at about 2 GiB, on top of everything else.

Set GOMEMLIMIT so the collector keeps up: to what the rest of the app needs plus max_concurrent times the memory. It isn't a hard limit, so set the replica's own limit at least that product higher still, or twice it when memory is near its 8 MiB minimum. With GOMEMLIMIT set that way, queues went past it by up to three quarters of the product at 64 MiB and above, and by up to nearly twice it at 8 MiB. For the example, that's a GOMEMLIMIT of 512 MiB and a replica limit of 1 GiB, each on top of everything else.

Each verification holds the memory its stored hash was made with, up to 1 GiB, so size for the largest memory stored hashes may carry, not only the configured one. After lowering memory, say from 128MiB to 64MiB, hashes made under the old value keep needing it until their users sign in again, and a corrupt or hostile row can ask for up to 1 GiB, so in the worst case the running hashes hold max_concurrent GiB. Raise memory only as far as the cap and the limit allow. Calls beyond the cap wait for a slot under their context, so a burst of sign-ins queues rather than running at once; a deadline on the request bounds the wait.

Raising a parameter doesn't invalidate stored hashes: each hash carries the parameters it was made with and verifies under them, and Verify reports it as needing a rehash, so it's redone at the user's next sign-in. A stored hash is refused with ErrInvalidHash, deriving nothing, when its parameters are outside fixed bounds far above any sane config (1 to 16 iterations, 1 to 255 lanes, 8 KiB per lane up to 1 GiB of memory, a salt of 8 to 64 bytes, a key of 16 to 64 bytes, at most 512 bytes in all), so a corrupt or hostile row can't crash the process or exhaust memory.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides the app's *Hasher from its Config and the Settings WithSettings or AsSettings give, or the defaults without them. List it once; the app supplies or provides the Config from its own config. |
| Config | The memory and concurrency cap, described under Configuration. |
| Settings | The developer's cost parameters. Each unset field means its default. |
| Settings.Iterations | Passes over memory, up to 16. Unset means DefaultIterations. |
| Settings.Parallelism | Lanes, up to 255. Unset means DefaultParallelism. |
| WithSettings | Supplies the app's Settings to Module. |
| AsSettings | Annotates a Settings value for fx.Supply, or a constructor returning one first for fx.Provide, to provide the app's Settings. Panics on anything else, such as a constructor returning a pointer. |
| DefaultMemory | The memory each hash uses when memory is unset: 64 MiB, a configsize.Bytes. |
| DefaultIterations | The passes over memory when Settings.Iterations is unset: 3. |
| DefaultParallelism | The lanes when Settings.Parallelism is unset: 4. |
| Hasher | Hashes and verifies passwords under its Config and Settings, with at most max_concurrent calls running at once. Safe for concurrent use. |
| New | Returns a Hasher over a Config and Settings, each unset field resolved to its default. It checks the Settings, failing with an error naming each problem's field path, and trusts the Config as given. |
| Hasher.Hash | Returns a password's argon2id PHC string under the configured parameters, with a random 16-byte salt and a 32-byte key, so two hashes of one password differ. Fails with ErrTooLong for a password over 1024 bytes, and with the context's error when it ends while waiting for a slot, hashing nothing. |
| Hasher.Verify | Reports whether a password matches a stored hash, under the hash's own parameters, comparing in constant time. A wrong password is a non-match with a nil error. Fails with ErrTooLong for a password over 1024 bytes, with ErrInvalidHash for a hash that isn't a well-formed argon2id PHC string of version 19 or is out of bounds, and with the context's error when it ends while waiting for a slot, deriving nothing. |
| Result | What Hasher.Verify reports. |
| Result.Match | Reports that the password matches the hash. |
| Result.NeedsRehash | Reports, on a match only, that the hash's memory, iterations or lanes differ from the configured ones, or its salt isn't 16 bytes or its key 32, so the caller should hash the password again and store it. |
| ErrInvalidHash | A stored hash that isn't a well-formed argon2id PHC string of version 19, or whose parameters, salt or key are out of bounds. |
| ErrTooLong | A password longer than 1024 bytes, which is neither hashed nor verified. |

## Usage

Passwords are hashed as the bytes given: the module doesn't normalise Unicode, so normalise consistently in the app, if at all, before both Hash and Verify. Password policy, such as a minimum length, is the app's validation.

### Standalone

New checks its Settings but trusts its Config, so validate a hand-built Config first: one the validator never saw, such as 2 GiB of memory, can make Hash panic or write hashes Verify refuses.

```go
cfg := password.Config{Memory: 32 * configsize.MiB}
if err := configvalidator.Validate(&cfg); err != nil {
	return err
}

hasher, err := password.New(cfg, password.Settings{Iterations: 4})
if err != nil {
	return err
}

hash, err := hasher.Hash(ctx, plaintext)
if err != nil {
	return err
}

res, err := hasher.Verify(ctx, plaintext, hash)
if err != nil {
	return err
}

if !res.Match {
	return errWrongPassword
}
```

Tests configure small parameters so the suite stays fast, below memory's 8 MiB floor, so they skip the validator. Keep them inside the bounds Verify accepts, at least 8 KiB of memory per lane, or Verify refuses the hashes they make: 64 KiB, 1 iteration and 1 lane is enough.

```go
hasher, err := password.New(password.Config{Memory: 64 << 10}, password.Settings{Iterations: 1, Parallelism: 1})
```

### With fx

```go
app := fx.New(
	password.Module,
	fx.Provide(func(c AppConfig) password.Config { return c.Password }),
	password.WithSettings(password.Settings{Iterations: 4}),
	fx.Provide(NewAccounts),
	fx.Invoke(register),
)
```

Sign-up hashes the password; sign-in verifies it and rehashes it when the parameters have changed since it was stored. For an unknown user, sign-in verifies against a dummy hash made with Hash at startup, so it carries the current parameters and takes about as long as signing in a user whose hash is under the current parameters; a user whose hash is under older ones takes their cost until it's rehashed, so timing doesn't reveal which accounts exist among users on the current parameters. For the same reason, every outcome a caller sees is the same for known and unknown users: an overlong password fails Verify with ErrTooLong against either hash, and a known user's corrupt hash, ErrInvalidHash, which fails at once without deriving, is logged on the server, verified against the dummy to take the same time, and answered as wrong credentials. Only a context ending while Verify waits for a slot comes back as an error, and it can happen to either.

```go
type AccountsParams struct {
	fx.In

	Hasher  *password.Hasher
	Queries *db.Queries
	Logger  *slog.Logger
}

type Accounts struct {
	hasher  *password.Hasher
	queries *db.Queries
	logger  *slog.Logger
	dummy   string
}

func NewAccounts(p AccountsParams) (*Accounts, error) {
	dummy, err := p.Hasher.Hash(context.Background(), "dummy password for unknown users")
	if err != nil {
		return nil, err
	}

	return &Accounts{hasher: p.Hasher, queries: p.Queries, logger: p.Logger, dummy: dummy}, nil
}

func (a *Accounts) SignUp(ctx context.Context, email, plaintext string) error {
	hash, err := a.hasher.Hash(ctx, plaintext)
	if err != nil {
		return err
	}

	return a.queries.CreateUser(ctx, db.CreateUserParams{Email: email, PasswordHash: hash})
}

func (a *Accounts) SignIn(ctx context.Context, email, plaintext string) (int64, error) {
	user, err := a.queries.UserByEmail(ctx, email)
	known := err == nil

	switch {
	case errors.Is(err, sql.ErrNoRows):
		user.PasswordHash = a.dummy
	case err != nil:
		return 0, err
	}

	res, err := a.hasher.Verify(ctx, plaintext, user.PasswordHash)

	switch {
	case errors.Is(err, password.ErrTooLong):
		return 0, errWrongCredentials
	case errors.Is(err, password.ErrInvalidHash):
		a.logger.ErrorContext(ctx, "stored password hash is invalid", slog.Int64("user_id", user.ID))

		if _, err := a.hasher.Verify(ctx, plaintext, a.dummy); err != nil {
			return 0, err
		}

		return 0, errWrongCredentials
	case err != nil:
		return 0, err
	case !known || !res.Match:
		return 0, errWrongCredentials
	}

	if res.NeedsRehash {
		if hash, err := a.hasher.Hash(ctx, plaintext); err == nil {
			_ = a.queries.ReplacePasswordHash(ctx, db.ReplacePasswordHashParams{
				ID: user.ID, OldHash: user.PasswordHash, NewHash: hash,
			})
		}
	}

	return user.ID, nil
}
```

The rehash replaces only the hash it verified:

```sql
-- name: ReplacePasswordHash :exec
UPDATE users SET password_hash = sqlc.arg(new_hash)
WHERE id = sqlc.arg(id) AND password_hash = sqlc.arg(old_hash);
```

The user can change their password while the sign-in derives the new hash. An update by ID alone would then put the old password back, so it would work again and the new one wouldn't. No row updated means just that, and needs no handling.

An unknown user is refused even when the password matches the dummy hash. A failed rehash leaves the old hash in place, which still verifies; the next sign-in tries again.
