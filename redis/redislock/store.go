package redislock

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/redis/redisclient"
)

// mode is the name Module registers the store under.
const mode = "redis"

// clientName is the name the store's client is built with, which its logs carry.
const clientName = "lock"

// The scripts each touch one key, KEYS[1], so a cluster routes them to the node owning it. ARGV[1] is the owner and
// ARGV[2] the TTL in milliseconds. A key past its expiry reads as absent, so an expired lease is free.
const (
	// acquireSource takes the key when it's absent or already the owner's, setting the TTL either way.
	acquireSource = `
local holder = redis.call("GET", KEYS[1])
if holder == false or holder == ARGV[1] then
	redis.call("SET", KEYS[1], ARGV[1], "PX", ARGV[2])
	return 1
end
return 0`

	// refreshSource resets the key's TTL only while the owner holds it.
	refreshSource = `
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return 0`

	// releaseSource deletes the key only while the owner holds it.
	releaseSource = `
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0`
)

// Params is [New]'s input.
type Params struct {
	fx.In

	// Config is the store's section. It's validated when the store opens, never when it's built.
	Config Config

	// Provider builds the store's client from [Config].Client, at redisclient's default developer settings, when the
	// store opens.
	Provider redisclient.Provider
}

// Store is the redis lock store. Building it connects to nothing and reads no file: [Store.Open] validates the
// [Config] and builds the client. Its calls need a successful Open first: before one, they fail and [Store.Close]
// does nothing.
type Store struct {
	cfg      Config
	provider redisclient.Provider
	acquire  *redis.Script
	refresh  *redis.Script
	release  *redis.Script

	// client is the client the last successful [Store.Open] built. It's atomic because a call in flight when a stop
	// began may still read it while the next start's Open replaces it.
	client atomic.Pointer[redis.UniversalClient]
}

// New returns a [Store] over p.
func New(p Params) *Store {
	return &Store{
		cfg:      p.Config,
		provider: p.Provider,
		acquire:  redis.NewScript(acquireSource),
		refresh:  redis.NewScript(refreshSource),
		release:  redis.NewScript(releaseSource),
	}
}

// Open validates the [Config], builds the client, named lock, at redisclient's default developer settings, and pings
// Redis within ctx, closing the client and failing when Redis doesn't answer or ctx ends first, by deadline or
// cancellation, with an error matching ctx's, since the client connects lazily. Opening again after [Store.Close]
// builds a fresh client. The store's calls run on their own contexts, never on ctx. Each returns once its context ends,
// even while Redis doesn't answer, as on a single node, where by default the client has no socket timeout: when the
// context is cancelled, with an error matching the context's; when it reaches its deadline without an answer or with a
// timeout, with [ErrNoAnswer], beside go-redis's own error where there is one; an error reply Redis sent comes back as
// it is, and so does go-redis's own timeout error when the client's read timeout, redisclient's default of 30s on a
// cluster or a Sentinel-managed primary, ends the call before the context does. A refresh's or release's [ErrNoAnswer]
// matches [context.DeadlineExceeded] too, as other stores' calls do; an acquire's never does, so lock reports a Redis
// that didn't answer within a wait apart from a busy name. A call abandoned that way may still reach Redis afterwards:
// an acquire abandoned when its context is cancelled before any deadline can land after lock's own release, leaving the
// name held until its TTL ends, with no handle believing it holds it, but never lets two owners hold it.
func (s *Store) Open(ctx context.Context) error {
	if err := s.cfg.validateSection(); err != nil {
		return fmt.Errorf("validating config: %w", err)
	}

	client, err := s.provider(redisclient.Spec{Config: s.cfg.Client}, redisclient.WithName(clientName))
	if err != nil {
		return fmt.Errorf("building client: %w", err)
	}

	err, done := await(ctx, func() error { return client.Ping(ctx).Err() })

	// Unlike a lease call's, the ping's error matches ctx's at the deadline too: nothing reads it as a busy name, and a
	// start that ran out of time reads as one.
	switch {
	case !done:
		err = ctx.Err()
	case err != nil && over(ctx):
		err = pingEnded(ctx, err)
	}

	if err != nil {
		return errors.Join(fmt.Errorf("pinging redis: %w", err), client.Close())
	}

	s.client.Store(&client)

	return nil
}

// Acquire takes name's key for owner when it's absent or already owner's, with ttl rounded up to whole milliseconds.
func (s *Store) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	return s.run(ctx, s.acquire, name, owner, true, millis(ttl))
}

// Refresh resets name's key to ttl, rounded up to whole milliseconds, while owner holds it.
func (s *Store) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	return s.run(ctx, s.refresh, name, owner, false, millis(ttl))
}

// Release deletes name's key while owner holds it.
func (s *Store) Release(ctx context.Context, name, owner string) (bool, error) {
	return s.run(ctx, s.release, name, owner, false)
}

// Close closes the client [Store.Open] built, and does nothing when none has. A call still in flight then fails with
// an error, go-redis's closed-client error or a connection error.
func (s *Store) Close(context.Context) error {
	client := s.client.Load()

	if client == nil {
		return nil
	}

	return (*client).Close()
}

// run runs script on name's key with owner and args and reports whether it returned 1. Once ctx ends it returns the
// error [ended] gives, hiding the deadline when hideDeadline is set, even while Redis doesn't answer; a script
// abandoned that way ends when Redis answers or the store closes, and may still take, extend or free the name, which
// the error leaves as an unknown outcome.
func (s *Store) run(
	ctx context.Context,
	script *redis.Script,
	name, owner string,
	hideDeadline bool,
	args ...any,
) (bool, error) {
	keys := []string{s.cfg.key(name)}

	argv := append([]any{owner}, args...)

	client := s.client.Load()

	if client == nil {
		return false, errNotOpen
	}

	cmd, done := await(ctx, func() *redis.Cmd { return script.Run(ctx, *client, keys, argv...) })

	if !done {
		return false, ended(ctx, nil, hideDeadline)
	}

	n, err := cmd.Int64()

	switch {
	case err == nil:
		return n == 1, nil
	case over(ctx):
		settle(ctx)

		return false, ended(ctx, err, hideDeadline)
	default:
		return false, err
	}
}

// await returns what call returns, and true, or false once ctx ends first. go-redis bounds a command by its context's
// deadline and by its socket timeouts, and by default redisclient sets none on a single node, so a cancelled ctx
// doesn't end a command Redis doesn't answer: call runs on its own goroutine while await waits for it or for ctx, and a
// call that completed as ctx ended reports its own result. A ctx that can't end runs call on the caller's goroutine. A
// read timeout shorter than ctx's deadline, such as redisclient's default 30s on a cluster, ends the command first,
// with go-redis's own timeout error, which comes back unchanged.
func await[T any](ctx context.Context, call func() T) (T, bool) {
	if ctx.Done() == nil {
		return call(), true
	}

	result := make(chan T, 1)

	go func() { result <- call() }()

	select {
	case v := <-result:
		return v, true
	case <-ctx.Done():
		select {
		case v := <-result:
			return v, true
		default:
			var zero T

			return zero, false
		}
	}
}

// over reports whether ctx has ended, or reached its deadline: a socket's read deadline, set from ctx's, can fire a
// moment before ctx's own timer, so a call can fail at the deadline while ctx.Err is still nil.
func over(ctx context.Context) bool {
	if ctx.Err() != nil {
		return true
	}

	deadline, ok := ctx.Deadline()

	return ok && !time.Now().Before(deadline)
}

// settle waits for a ctx that is [over] to report itself ended, so a caller checking ctx.Err after the call, as lock
// does to classify a failure, sees it ended. Its deadline has passed, so its timer fires at once.
func settle(ctx context.Context) {
	<-ctx.Done()
}

// pingEnded returns the error for a ping that failed with err once ctx is [over]: err, matching ctx's error too, which
// it gains unless it already matches it. Unlike a lease call's, it matches ctx's error at the deadline too: nothing
// reads it as a busy name, and a start that ran out of time reads as one.
func pingEnded(ctx context.Context, err error) error {
	settle(ctx)

	if errors.Is(err, ctx.Err()) {
		return err
	}

	return fmt.Errorf("%w: %w", ctx.Err(), err)
}

// ended returns the error for a lease call whose ctx has ended, with err the call's own error, or nil when it was
// abandoned. A reply Redis sent, such as OOM or WRONGTYPE, is the call's own result and comes back unchanged. Otherwise
// a cancelled ctx gives an error matching ctx's, beside err. A deadline gives [ErrNoAnswer] for an abandoned call, a
// timeout or a context error, beside err unless err is the deadline itself, which says no more; any other error, such
// as a refused connection, comes back unchanged. With hideDeadline, for an acquire, [ErrNoAnswer] never matches
// [context.DeadlineExceeded], which lock reads as its wait running out on a busy name, so an err matching it keeps only
// its text; without it, for a refresh or a release, [ErrNoAnswer] matches ctx's error too, as other stores' calls
// do.
func ended(ctx context.Context, err error, hideDeadline bool) error {
	if _, ok := errors.AsType[redis.Error](err); ok {
		return err
	}

	if errors.Is(ctx.Err(), context.Canceled) {
		if err == nil || errors.Is(err, ctx.Err()) {
			return ctx.Err()
		}

		return fmt.Errorf("%w: %w", ctx.Err(), err)
	}

	var noAnswer error

	switch {
	case err == nil || err == context.DeadlineExceeded: //nolint:errorlint // Only the deadline itself says no more.
		noAnswer = ErrNoAnswer
	case hideDeadline && errors.Is(err, context.DeadlineExceeded):
		noAnswer = fmt.Errorf("%w: %s", ErrNoAnswer, err.Error())
	case timeout(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		noAnswer = fmt.Errorf("%w: %w", ErrNoAnswer, err)
	default:
		return err
	}

	if hideDeadline || errors.Is(noAnswer, ctx.Err()) {
		return noAnswer
	}

	return fmt.Errorf("%w: %w", noAnswer, ctx.Err())
}

// timeout reports whether err is a timeout, such as a socket's read deadline passing.
func timeout(err error) bool {
	t, ok := errors.AsType[interface {
		error
		Timeout() bool
	}](err)

	return ok && t.Timeout()
}

// millis returns ttl in whole milliseconds, rounded up, so a lease never ends before its TTL.
func millis(ttl time.Duration) int64 {
	return int64((ttl + time.Millisecond - 1) / time.Millisecond)
}
