package cache

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// The suffixes of the keys [Cache.Flexible] derives from a key: "#" is refused in callers' keys, so these never collide
// with one.
const (
	freshSuffix      = "#fresh"
	refreshingSuffix = "#refreshing"
)

// marker is the value of a key's fresh marker, whose presence is all that counts.
const marker = "1"

// Flexible returns key's value decoded as T, serving it stale while refreshing it. It stores fn's result for ttl and a
// marker for fresh, both expiring on the store's clock. While the marker lasts, the value is returned. Once it's gone
// and the value remains, the value is returned at once, and the one replica that claims the refresh for the value's
// remaining lifetime calls fn in the background, on a context detached from ctx and bounded by that lifetime, and
// replaces the value when fn succeeds; a failed refresh keeps the stale value and is logged once per run of refresh
// failures, not when its own window ended it. The claim is given up when the refresh ends, however it ends, and when a
// read-through stores a new value, so the next stale read of that value can refresh it. The refresh holds a waiter on
// key's flight, so callers joining it and leaving never cancel it; the app stopping does, and waits for it. With no
// value, or one that doesn't decode as T, it reads through as [Cache.Remember] does. Read a key with Flexible or
// [Cache.Remember], never both: they share its load, so whichever starts it decides the lifetime and whether the marker
// is written. It fails with [ErrInvalidLifetime] unless 0 < fresh < ttl, and with [ErrInvalidKey] or [ErrNotStarted],
// without calling the store.
func (c *Cache) Flexible[T any](ctx context.Context, key string, fresh, ttl time.Duration,
	fn func(context.Context) (T, error),
) (T, error) {
	var zero T

	if fresh <= 0 || fresh >= ttl {
		return zero, fmt.Errorf("%w: fresh %s, ttl %s", ErrInvalidLifetime, fresh, ttl)
	}

	s, err := c.begin(key)
	if err != nil {
		return zero, err
	}

	entries, err := getMany(ctx, s, []string{key, key + freshSuffix})
	if err != nil {
		c.instr.count(ctx, opFlexible, outcomeError)

		return zero, fmt.Errorf("getting cache key %s: %w", key, err)
	}

	load := func(ctx context.Context) (loaded, error) {
		return c.loadAndStore(ctx, opFlexible, key, encoded(key, fn), func(ctx context.Context, b []byte) error {
			// The marker is written only over a stored value, so a failed write never marks the old one fresh; the
			// claim is given up whatever the writes return.
			writeErr := put(ctx, s, key, b, ttl)
			if writeErr == nil {
				writeErr = put(ctx, s, key+freshSuffix, []byte(marker), fresh)
			}

			return errors.Join(writeErr, forget(ctx, s, key+refreshingSuffix))
		})
	}

	v, ok := decodeHit[T](key, entries[0].Value)

	if !ok {
		return c.readThrough[T](ctx, opFlexible, key, load)
	}

	// A value in its last instant may report no lifetime left (a Redis PTTL of 0), which a claim can't be given.
	if entries[1].Value == nil && entries[0].TTL > 0 {
		if err = c.refresh(ctx, s, key, entries[0].TTL, load); err != nil {
			c.instr.count(ctx, opFlexible, outcomeError)

			return zero, err
		}
	}

	c.instr.count(ctx, opFlexible, outcomeHit)

	return v, nil
}

// refresh claims key's refresh on s for window, the value's remaining lifetime, and, when it wins, runs load as key's
// flight in the background, on a context detached from ctx, bounded by window and cancelled when the cache stops,
// tracked so stopping waits for it. The refresh gives up its claim when it ends, however it ends. It returns once the
// claim is settled, with the claim's error, or once ctx ends, leaving the claim and any refresh it wins to carry on.
func (c *Cache) refresh(ctx context.Context, s Store, key string, window time.Duration,
	load func(context.Context) (loaded, error),
) error {
	stop, ok := c.track()

	if !ok {
		// Stopping: no refresh would run, so none is claimed.
		return nil
	}

	settled := make(chan error, 1)

	go func() {
		defer c.work.Done()

		if !claim(ctx, stop, s, key, window, settled) {
			return
		}

		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), window)
		defer cancel()

		defer context.AfterFunc(stop, cancel)()

		l, loadErr := c.load(rctx, key, load)
		if loadErr == nil {
			// The load's write gave up the claim; giving it up again could free one another replica took since. A
			// write that failed is logged as one, so it doesn't end a run of refresh failures.
			if l.writeErr == nil {
				c.refreshFailing.Store(false)
			}

			return
		}

		c.refreshFailed(rctx, stop, key, loadErr)

		releaseCtx, release := context.WithTimeout(context.WithoutCancel(rctx), detachedTimeout)
		defer release()

		// A claim this fails to give up lapses with the value.
		_ = s.Forget(releaseCtx, key+refreshingSuffix)
	}()

	select {
	case err := <-settled:
		return err
	case <-ctx.Done():
		return fmt.Errorf("claiming refresh of cache key %s: %w", key, ctx.Err())
	}
}

// claim claims key's refresh on s for window, reporting whether it won, and sends settled the outcome. It runs on a
// context detached from ctx and bounded by detachedTimeout: a store can write a claim and lose the reply when the
// caller's context ends, which would leave a claim nobody knows they hold, and the value stale for all of window. A
// claim that fails even so may have been written, so it's given up, by its own token, since the key may hold the claim
// of another replica.
func claim(ctx, stop context.Context, s Store, key string, window time.Duration, settled chan<- error) bool {
	token := []byte(rand.Text())

	claimCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), detachedTimeout)
	defer cancel()

	defer context.AfterFunc(stop, cancel)()

	won, err := s.CompareAndSwap(claimCtx, key+refreshingSuffix, nil, token, window)
	if err == nil {
		settled <- nil

		return won
	}

	settled <- fmt.Errorf("claiming refresh of cache key %s: %w", key, err)

	releaseCtx, release := context.WithTimeout(context.WithoutCancel(ctx), detachedTimeout)
	defer release()

	_, _ = s.CompareAndSwap(releaseCtx, key+refreshingSuffix, token, nil, 0)

	return false
}

// refreshFailed logs key's failed refresh at warn, once per run of refresh failures, unless the app stopping or the
// refresh's own window ending cut it short.
func (c *Cache) refreshFailed(rctx, stop context.Context, key string, err error) {
	if stop.Err() != nil || errors.Is(rctx.Err(), context.DeadlineExceeded) {
		return
	}

	if !c.refreshFailing.Swap(true) {
		c.logger.LogAttrs(rctx, slog.LevelWarn, "refreshing cache value",
			slog.String("key", key), slog.String("error", err.Error()))
	}
}
