package cache

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strconv"
	"time"

	"golang.org/x/sync/singleflight"
)

// flight is one call of a key's loader that callers in this process share: its singleflight key, unique to the call,
// the context it runs on, derived from the caller that started it, detached from every caller and cancelled when the
// cache stops or the last caller waiting on it leaves, and how many callers wait.
type flight struct {
	call    string
	ctx     context.Context //nolint:containedctx // The load's own context, shared by its callers.
	cancel  context.CancelFunc
	waiters int
}

// Remember returns key's value decoded as T when it holds one, and otherwise calls fn and stores its result for ttl,
// returning it. A stored value that doesn't decode as T counts as missing. Concurrent misses of one key in this
// process share one call of fn, which runs on a context detached from every caller, keeping the values of the caller
// that started it: each caller waits under its own context and returns its error when it ends first, while the load
// goes on for the rest, and the load's context is cancelled once every caller has left, or when the app stops. A
// caller arriving once the call has finished starts a new one on its own context. fn's error reaches every
// caller, with nothing stored, and a panic in fn fails every caller with [ErrLoaderPanic]. A store failure is returned
// too, except a failure to store fn's result: the caller then gets the result with a nil error, and the failure is
// counted on cache.write_failures and logged. Read a key with Remember or [Cache.Flexible], never both: they share its
// load, so whichever starts it decides the lifetime and whether Flexible's marker is written. A ttl of zero or less
// stores nothing. It fails with [ErrInvalidKey] or
// [ErrNotStarted] without calling the store.
func (c *Cache) Remember[T any](ctx context.Context, key string, ttl time.Duration, fn func(context.Context) (T, error),
) (T, error) {
	var zero T

	s, err := c.begin(key)
	if err != nil {
		return zero, err
	}

	b, _, err := s.Get(ctx, key)
	if err != nil {
		c.instr.count(ctx, opRemember, outcomeError)

		return zero, fmt.Errorf("getting cache key %s: %w", key, err)
	}

	if v, ok := decodeHit[T](key, b); ok {
		c.instr.count(ctx, opRemember, outcomeHit)

		return v, nil
	}

	return c.readThrough[T](ctx, opRemember, key, func(ctx context.Context) (loaded, error) {
		return c.loadAndStore(ctx, opRemember, key, encoded(key, fn), func(ctx context.Context, b []byte) error {
			return put(ctx, s, key, b, ttl)
		})
	})
}

// readThrough runs load as key's shared flight and decodes what it returns as T, counting op's outcome.
func (c *Cache) readThrough[T any](ctx context.Context, op operation, key string,
	load func(context.Context) (loaded, error),
) (T, error) {
	var zero T

	l, err := c.load(ctx, key, load)
	if err != nil {
		c.instr.count(ctx, op, outcomeError)

		return zero, err
	}

	v, err := decode[T](key, l.value)
	if err != nil {
		c.instr.count(ctx, op, outcomeError)

		return zero, err
	}

	c.instr.count(ctx, op, outcomeMiss)

	return v, nil
}

// decodeHit returns b decoded as T, reporting false when b is nil or doesn't decode as T.
func decodeHit[T any](key string, b []byte) (T, bool) {
	if b == nil {
		var zero T

		return zero, false
	}

	v, err := decode[T](key, b)

	return v, err == nil
}

// encoded returns fn with its result encoded as JSON.
func encoded[T any](key string, fn func(context.Context) (T, error)) func(context.Context) ([]byte, error) {
	return func(ctx context.Context) ([]byte, error) {
		v, err := fn(ctx)
		if err != nil {
			return nil, err
		}

		return encode(key, v)
	}
}

// loaded is what a shared load returns: the encoded value, and the error storing it failed with, if any, which its
// callers don't see but a background refresh does.
type loaded struct {
	value    []byte
	writeErr error
}

// loadAndStore calls load inside a load span, turning a panic into [ErrLoaderPanic] there, and keeps its result with
// store, on a context detached from ctx and bounded by detachedTimeout. A failed store doesn't fail the load: it's
// counted on cache.write_failures under op, apart from the callers' outcomes, logged once per run of such failures,
// and reported in the result's writeErr.
func (c *Cache) loadAndStore(ctx context.Context, op operation, key string, load func(context.Context) ([]byte, error),
	store func(context.Context, []byte) error,
) (loaded, error) {
	b, err := c.instr.load(ctx, key, func(ctx context.Context) ([]byte, error) { return recovered(ctx, load) })
	if err != nil {
		return loaded{}, err
	}

	// The write outlives the flight's cancellation, so a caller leaving or the app stopping after the load returned
	// doesn't fail a write to a healthy store.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), detachedTimeout)
	defer cancel()

	if err = store(wctx, b); err != nil {
		c.instr.writeFailed(ctx, op)

		if !c.writeFailing.Swap(true) {
			c.logger.LogAttrs(ctx, slog.LevelWarn, "storing loaded cache value",
				slog.String("key", key), slog.String("error", err.Error()))
		}

		return loaded{value: b, writeErr: err}, nil
	}

	c.writeFailing.Store(false)

	return loaded{value: b}, nil
}

// load runs fn once for key across concurrent callers in this process and returns its result, or ctx's error when ctx
// ends first. fn runs on the flight's context and is tracked, so stopping the cache waits for it.
func (c *Cache) load(ctx context.Context, key string, fn func(context.Context) (loaded, error)) (loaded, error) {
	f, ch, err := c.join(ctx, key, fn)
	if err != nil {
		return loaded{}, err
	}

	defer c.leave(key, f)

	select {
	case r := <-ch:
		if r.Err != nil {
			return loaded{}, r.Err
		}

		l, _ := r.Val.(loaded)

		return l, nil
	case <-ctx.Done():
		return loaded{}, ctx.Err()
	}
}

// join adds a waiter to key's flight, starting one from ctx when there is none or the last has finished its call, and
// joins the flight's call of fn, which the flight's starter starts. Each flight's call has a singleflight key of its
// own, and a finished flight leaves the map before its call returns, so a caller never joins a finished call nor
// starts one on another caller's context. Joining and calling happen under one lock, so a counted waiter is always on
// the call.
func (c *Cache) join(ctx context.Context, key string, fn func(context.Context) (loaded, error)) (*flight,
	<-chan singleflight.Result, error,
) {
	c.mu.RLock()
	stop := c.stop
	c.mu.RUnlock()

	if stop == nil {
		return nil, nil, ErrNotStarted
	}

	c.flightsMu.Lock()
	defer c.flightsMu.Unlock()

	f := c.flights[key]

	if f == nil {
		c.flightSeq++

		fctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		unhook := context.AfterFunc(stop, cancel)
		f = &flight{call: strconv.FormatUint(c.flightSeq, 10), ctx: fctx, cancel: func() {
			unhook()
			cancel()
		}}
		c.flights[key] = f
	}

	f.waiters++

	ch := c.group.DoChan(f.call, func() (any, error) {
		defer c.finish(key, f)

		if _, ok := c.track(); !ok {
			return nil, ErrNotStarted
		}

		defer c.work.Done()

		return recovered(f.ctx, fn)
	})

	return f, ch, nil
}

// finish takes f out of the flights once its call has run, so the next caller starts a flight of its own.
func (c *Cache) finish(key string, f *flight) {
	c.flightsMu.Lock()
	defer c.flightsMu.Unlock()

	if c.flights[key] == f {
		delete(c.flights, key)
	}
}

// recovered runs fn, turning a panic into an error matching [ErrLoaderPanic] that carries the panic's value and stack,
// so it reaches every waiter as a loader's error does rather than killing the process from the flight's goroutine.
// loadAndStore runs the loader through it inside the load span, and the flight runs its whole call through it, so a
// panicking store write fails the load too.
func recovered[V any](ctx context.Context, fn func(context.Context) (V, error)) (V, error) {
	var (
		v   V
		err error
	)

	func() {
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("%w: %v\n%s", ErrLoaderPanic, p, debug.Stack())
			}
		}()

		v, err = fn(ctx)
	}()

	return v, err
}

// leave removes a waiter from f. The last one cancels its load's context and takes it out of the flights, so the
// next caller starts a fresh load rather than joining a cancelled one.
func (c *Cache) leave(key string, f *flight) {
	c.flightsMu.Lock()
	defer c.flightsMu.Unlock()

	f.waiters--

	if f.waiters > 0 {
		return
	}

	f.cancel()

	if c.flights[key] == f {
		delete(c.flights, key)
	}
}
