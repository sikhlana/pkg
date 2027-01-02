package rediscache

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

// clientPrefix starts the name each store's client is built with, followed by its instance name, which the client's
// logs, spans and pool metrics carry.
const clientPrefix = "cache."

// scanCount is the COUNT hint each SCAN of a flush passes, and so roughly how many keys each UNLINK batch holds.
const scanCount = 500

// The scripts each touch one key, KEYS[1], so a cluster routes them to the node owning it. A key past its expiry reads
// as absent.
const (
	// getSource returns the key's value and its PTTL, read together, or nil when the key holds none.
	getSource = `
local value = redis.call("GET", KEYS[1])
if value == false then
	return false
end
return {value, redis.call("PTTL", KEYS[1])}`

	// swapSource writes ARGV[4] for ARGV[5] milliseconds, or deletes the key when ARGV[3] is "0", only when the key
	// holds ARGV[2], or holds nothing when ARGV[1] is "0", and returns 1 when it did.
	swapSource = `
local current = redis.call("GET", KEYS[1])
if ARGV[1] == "1" then
	if current ~= ARGV[2] then
		return 0
	end
elseif current ~= false then
	return 0
end
if ARGV[3] == "1" then
	redis.call("SET", KEYS[1], ARGV[4], "PX", ARGV[5])
else
	redis.call("DEL", KEYS[1])
end
return 1`

	// incrementSource adds ARGV[1] to the key, keeping its expiry, as INCRBY does, only when the key exists, and returns
	// the result, or nil when the key holds nothing. The result is read back as the text Redis holds, since Lua keeps
	// INCRBY's reply as a double, which rounds it past 2^53.
	incrementSource = `
if redis.call("EXISTS", KEYS[1]) == 0 then
	return false
end
redis.call("INCRBY", KEYS[1], ARGV[1])
return redis.call("GET", KEYS[1])`
)

// Params is [New]'s input, a plain struct: [Module] builds one store per instance resolving to redis, and a caller
// building a store by hand fills it.
type Params struct {
	// Name is the instance name the store is declared under, which names its client and keys its section's problems
	// cache.<name>.redis.<key>. Required, by cache's rule for an instance name: lowercase letters, digits, "-" and "_"
	// only.
	Name string

	// Config is the store's section. It's validated when the store opens, never when it's built.
	Config Config

	// Provider builds the store's client from [Config].Client, at redisclient's default developer settings, when the
	// store opens.
	Provider redisclient.Provider
}

// Store is the redis cache store, a [cache.ManyStore]. Building it connects to nothing and reads no file:
// [Store.Open] validates the [Config] and builds the client. Its calls need a successful Open first: before one, they
// fail and [Store.Close] does nothing.
type Store struct {
	name      string
	cfg       Config
	provider  redisclient.Provider
	namespace string
	get       *redis.Script
	swap      *redis.Script
	increment *redis.Script

	// client is the client the last successful [Store.Open] built. It's atomic because a call in flight when a stop
	// began may still read it while the next start's Open replaces it.
	client atomic.Pointer[redis.UniversalClient]
}

// New returns a [Store] over p. It fails with [cache.ErrInvalidName] for an empty name or one holding a character other
// than a lowercase letter, a digit, "-" or "_", as cache refuses for an instance.
func New(p Params) (*Store, error) {
	if err := wiring.CheckName(p.Name); err != nil {
		return nil, err //nolint:wrapcheck // fxwiring's error names rediscache and the name.
	}

	return &Store{
		name:      p.Name,
		cfg:       p.Config,
		provider:  p.Provider,
		namespace: p.Config.namespace(),
		get:       redis.NewScript(getSource),
		swap:      redis.NewScript(swapSource),
		increment: redis.NewScript(incrementSource),
	}, nil
}

// Open validates the [Config], builds the client, named cache.<name>, at redisclient's default developer settings,
// and pings Redis within ctx, closing the client and failing when Redis doesn't answer or ctx ends first, with an
// error matching ctx's, since the client connects lazily. Opening again after [Store.Close] builds a fresh client. The
// store's calls run on their own contexts, never on ctx, and each returns once its context ends, even while Redis
// doesn't answer, as on a single node, where by default the client has no socket timeout, with an error matching the
// context's: at the deadline when the context has one, even if it's cancelled earlier, and on cancellation when it has
// none. An error reply Redis sent comes back as it is. A write abandoned on cancellation may still reach Redis
// afterwards. The same holds for ctx and the ping.
func (s *Store) Open(ctx context.Context) error {
	if err := s.cfg.validateSection(s.name); err != nil {
		return fmt.Errorf("validating config: %w", err)
	}

	client, err := s.provider(redisclient.Spec{Config: s.cfg.Client}, redisclient.WithName(clientPrefix+s.name))
	if err != nil {
		return fmt.Errorf("building client: %w", err)
	}

	err, done := await(ctx, func() error { return client.Ping(ctx).Err() })

	switch {
	case !done:
		err = ctx.Err()
	case err != nil && over(ctx):
		err = ended(ctx, err)
	}

	if err != nil {
		return errors.Join(fmt.Errorf("pinging redis: %w", err), client.Close())
	}

	s.client.Store(&client)

	return nil
}

// Get returns key's value and its remaining lifetime, read together by one script. A key with no expiry, written
// outside the cache, reports the largest lifetime.
func (s *Store) Get(ctx context.Context, key string) ([]byte, time.Duration, error) {
	client, err := s.conn()
	if err != nil {
		return nil, 0, err
	}

	cmd, err := run(ctx, func() *redis.Cmd { return s.get.Run(ctx, client, []string{s.key(key)}) })

	return entry(cmd, err)
}

// Put stores value under key with SET, for ttl rounded up to whole milliseconds.
func (s *Store) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	client, err := s.conn()
	if err != nil {
		return err
	}

	_, err = run(ctx, func() *redis.StatusCmd { return client.Set(ctx, s.key(key), value, millis(ttl)) })

	return err
}

// CompareAndSwap replaces key's value with value, for ttl rounded up to whole milliseconds, or deletes it when value
// is nil, only when it holds old, or nothing when old is nil, in one script.
func (s *Store) CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error) {
	client, err := s.conn()
	if err != nil {
		return false, err
	}

	args := []any{flag(old != nil), old, flag(value != nil), value, millis(ttl).Milliseconds()}

	cmd, err := run(ctx, func() *redis.Cmd { return s.swap.Run(ctx, client, []string{s.key(key)}, args...) })
	if err != nil {
		return false, err
	}

	n, err := cmd.Int64()

	return n == 1, err
}

// Increment adds by to key's integer with INCRBY, in one script that runs only when the key exists, keeping its
// expiry. Redis's refusals map to [cache.ErrNotInteger] and [cache.ErrOverflow].
func (s *Store) Increment(ctx context.Context, key string, by int64) (int64, bool, error) {
	client, err := s.conn()
	if err != nil {
		return 0, false, err
	}

	cmd, err := run(ctx, func() *redis.Cmd { return s.increment.Run(ctx, client, []string{s.key(key)}, by) })

	switch {
	case errors.Is(err, redis.Nil):
		return 0, false, nil
	case err != nil:
		return 0, false, incrementError(err)
	}

	n, err := cmd.Int64()

	return n, err == nil, err
}

// Forget removes key with UNLINK.
func (s *Store) Forget(ctx context.Context, key string) error {
	client, err := s.conn()
	if err != nil {
		return err
	}

	_, err = run(ctx, func() *redis.IntCmd { return client.Unlink(ctx, s.key(key)) })

	return err
}

// Flush removes every key under the store's namespace, SCANning each primary, every one of a cluster's, and UNLINKing
// what it finds in batches. Other keys in the Redis, other services' and this service's locks among them, stay.
func (s *Store) Flush(ctx context.Context) error {
	client, err := s.conn()
	if err != nil {
		return err
	}

	err, done := await(ctx, func() error {
		if cluster, ok := client.(*redis.ClusterClient); ok {
			return cluster.ForEachMaster(ctx, func(ctx context.Context, node *redis.Client) error {
				return s.flushNode(ctx, node)
			})
		}

		return s.flushNode(ctx, client)
	})

	return settled(ctx, err, done)
}

// GetMany reads keys with one pipeline of the get script, through EVALSHA, falling back to EVAL once when Redis
// doesn't have the script. go-redis splits the pipeline by slot on a cluster.
func (s *Store) GetMany(ctx context.Context, keys []string) ([]cache.Entry, error) {
	cmds, err := s.pipelineGet(ctx, keys, s.get.EvalSha)

	if err == nil && noScript(cmds) {
		cmds, err = s.pipelineGet(ctx, keys, s.get.Eval)
	}

	if err != nil {
		return nil, err
	}

	entries := make([]cache.Entry, len(cmds))

	for i, cmd := range cmds {
		value, ttl, entryErr := entry(cmd, cmd.Err())
		if entryErr != nil {
			return nil, entryErr
		}

		entries[i] = cache.Entry{Value: value, TTL: ttl}
	}

	return entries, nil
}

// PutMany stores values with one pipeline of SET, each for ttl rounded up to whole milliseconds.
func (s *Store) PutMany(ctx context.Context, values map[string][]byte, ttl time.Duration) error {
	client, err := s.conn()
	if err != nil {
		return err
	}

	err, done := await(ctx, func() error {
		pipe := client.Pipeline()

		for key, value := range values {
			pipe.Set(ctx, s.key(key), value, millis(ttl))
		}

		_, execErr := pipe.Exec(ctx)

		return execErr
	})

	return settled(ctx, err, done)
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

// conn returns the client [Store.Open] built, or an error when none has.
func (s *Store) conn() (redis.UniversalClient, error) {
	client := s.client.Load()

	if client == nil {
		return nil, errNotOpen
	}

	return *client, nil
}

// key returns the Redis key the cache key lives under.
func (s *Store) key(key string) string {
	return s.namespace + key
}

// pipelineGet runs the get script on every key in one pipeline with eval, and returns each key's command. A command's
// own failure, a missing key's redis.Nil among them, is left on the command.
func (s *Store) pipelineGet(
	ctx context.Context,
	keys []string,
	eval func(ctx context.Context, c redis.Scripter, keys []string, args ...any) *redis.Cmd,
) ([]*redis.Cmd, error) {
	type result struct {
		cmds []*redis.Cmd
		err  error
	}

	client, err := s.conn()
	if err != nil {
		return nil, err
	}

	r, done := await(ctx, func() result {
		pipe := client.Pipeline()
		cmds := make([]*redis.Cmd, len(keys))

		for i, key := range keys {
			cmds[i] = eval(ctx, pipe, []string{s.key(key)})
		}

		_, execErr := pipe.Exec(ctx)

		// Exec reports the first command's failure; each command keeps its own, read per key.
		if execErr != nil && pipelineFailed(cmds, execErr) {
			return result{err: execErr}
		}

		return result{cmds: cmds}
	})

	if err = settled(ctx, r.err, done); err != nil {
		return nil, err
	}

	return r.cmds, nil
}

// flushNode SCANs node for the store's keys and UNLINKs each batch in one pipeline, one key per command, since a
// cluster node refuses a multi-key command across slots.
func (s *Store) flushNode(ctx context.Context, node redis.UniversalClient) error {
	var cursor uint64

	for {
		keys, next, err := node.Scan(ctx, cursor, s.namespace+"*", scanCount).Result()
		if err != nil {
			return fmt.Errorf("scanning keys: %w", err)
		}

		if len(keys) > 0 {
			pipe := node.Pipeline()

			for _, key := range keys {
				pipe.Unlink(ctx, key)
			}

			if _, execErr := pipe.Exec(ctx); execErr != nil {
				return fmt.Errorf("unlinking keys: %w", execErr)
			}
		}

		if next == 0 {
			return nil
		}

		cursor = next
	}
}

// pipelineFailed reports whether err, the error a pipeline's Exec returned, or any of cmds' errors failed the pipeline
// rather than one command. A command's own failure is a reply Redis sent, a missing key's redis.Nil or a missing
// script's NOSCRIPT among them, read per key. Any other error, such as a timeout or a dropped connection, is the
// pipeline's, so it's classified as a single call's error is: go-redis stamps it on every command a node's batch held,
// and on a cluster Exec returns the first failed command in the order they were added, so a missing key's redis.Nil
// can come before another node's timeout.
func pipelineFailed(cmds []*redis.Cmd, err error) bool {
	if !reply(err) {
		return true
	}

	carried := false

	for _, cmd := range cmds {
		cmdErr := cmd.Err()

		if cmdErr != nil && !reply(cmdErr) {
			return true
		}

		carried = carried || cmdErr == err //nolint:errorlint // Exec returns one command's own error.
	}

	return !carried
}

// reply reports whether err is a reply Redis sent.
func reply(err error) bool {
	_, ok := errors.AsType[redis.Error](err)

	return ok
}

// noScript reports whether any of cmds failed because Redis doesn't have the script.
func noScript(cmds []*redis.Cmd) bool {
	for _, cmd := range cmds {
		if err := cmd.Err(); err != nil && redis.HasErrorPrefix(err, "NOSCRIPT") {
			return true
		}
	}

	return false
}

// entry returns the value and lifetime a get script's cmd returned, with err the command's error: nothing for a
// missing key, or for one in its last millisecond, whose PTTL reads 0, as cache.Memory reports a value with no
// lifetime left, and the largest lifetime for a key with no expiry.
func entry(cmd *redis.Cmd, err error) ([]byte, time.Duration, error) {
	if errors.Is(err, redis.Nil) {
		return nil, 0, nil
	}

	if err != nil {
		return nil, 0, err
	}

	reply, err := cmd.Slice()
	if err != nil {
		return nil, 0, err
	}

	if len(reply) != 2 {
		return nil, 0, fmt.Errorf("reading get script reply: unexpected %v", reply)
	}

	value, isString := reply[0].(string)
	pttl, isInt := reply[1].(int64)

	if !isString || !isInt {
		return nil, 0, fmt.Errorf("reading get script reply: unexpected %v", reply)
	}

	switch {
	case pttl == 0:
		return nil, 0, nil
	case pttl < 0:
		return []byte(value), time.Duration(math.MaxInt64), nil
	}

	return []byte(value), time.Duration(pttl) * time.Millisecond, nil
}

// incrementError maps Redis's refusal of an INCRBY to [cache.ErrNotInteger] or [cache.ErrOverflow], keeping Redis's
// error, and returns any other error unchanged.
func incrementError(err error) error {
	msg := err.Error()

	switch {
	case strings.Contains(msg, "not an integer or out of range"):
		return fmt.Errorf("%w: %w", cache.ErrNotInteger, err)
	case strings.Contains(msg, "would overflow"):
		return fmt.Errorf("%w: %w", cache.ErrOverflow, err)
	default:
		return err
	}
}

// run runs call, a single command, and returns it with its error, which once ctx ends is the error [ended] gives,
// even while Redis doesn't answer: at ctx's deadline when it has one, even if it's cancelled earlier, and on
// cancellation when it has none, as [await] says. An abandoned command returns a nil command.
func run[T redis.Cmder](ctx context.Context, call func() T) (T, error) {
	cmd, done := await(ctx, call)

	if !done {
		return cmd, ctx.Err()
	}

	err := cmd.Err()

	if err == nil || errors.Is(err, redis.Nil) || !over(ctx) {
		return cmd, err
	}

	return cmd, ended(ctx, err)
}

// settled returns err, what a call [await] waited for returned, or ctx's error when it was abandoned, or the error
// [ended] gives when it failed once ctx was [over].
func settled(ctx context.Context, err error, done bool) error {
	switch {
	case !done:
		return ctx.Err()
	case err != nil && over(ctx):
		return ended(ctx, err)
	default:
		return err
	}
}

// await returns what call returns, and true, or false once ctx ends first. A ctx with a deadline, or one that can't
// end, runs call on the caller's goroutine: go-redis bounds the command, its wait for a pooled connection included, by
// the deadline, so the hot path pays no goroutine or channel. A cancellable ctx with no deadline does need one: by
// default redisclient sets no socket timeout on a single node, so a cancellation alone doesn't end a command Redis
// doesn't answer. call then runs on its own goroutine while await waits for it or for ctx, and a call that completed
// as ctx ended reports its own result; an abandoned one holds its pooled connection until Redis answers or the client
// closes.
func await[T any](ctx context.Context, call func() T) (T, bool) {
	if _, ok := ctx.Deadline(); ok || ctx.Done() == nil {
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

// ended returns the error for a call that failed with err once ctx was [over]: a reply Redis sent, such as OOM or
// WRONGTYPE, unchanged, and otherwise err matching ctx's error too, which it gains unless it already matches it. It
// waits for ctx to report itself ended first, so the error matches it; its deadline has passed, so its timer fires at
// once.
func ended(ctx context.Context, err error) error {
	<-ctx.Done()

	if reply(err) || errors.Is(err, ctx.Err()) {
		return err
	}

	return fmt.Errorf("%w: %w", ctx.Err(), err)
}

// flag returns "1" for true and "0" for false, a script's view of an optional argument.
func flag(set bool) string {
	if set {
		return "1"
	}

	return "0"
}

// millis returns ttl rounded up to whole milliseconds, so a value never expires before its lifetime, or rounded down
// when rounding up wouldn't fit a duration.
func millis(ttl time.Duration) time.Duration {
	whole := ttl.Truncate(time.Millisecond)

	if whole == ttl || whole > math.MaxInt64-time.Millisecond {
		return whole
	}

	return whole + time.Millisecond
}
