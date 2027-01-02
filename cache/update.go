package cache

import (
	"context"
	"fmt"
	"time"
)

// Update changes key's value from what it holds, in one compare-and-swap. It calls fn with the value decoded as T,
// the lifetime it has left and whether key holds one (the zero T and 0 when it doesn't), and when fn asks to write,
// stores next for nextTTL only if key is unchanged since it was read; a nextTTL of zero or less removes key instead.
// When a concurrent write wins, it reads again and calls fn again, so fn may run several times and keeps no side
// effects. It reports whether it wrote: false when fn declined, leaving key untouched, or asked to remove a key that
// holds nothing. When the store is [Layered], it reads from the store beneath and still writes through the layer, so a
// copy the layer keeps, which may be stale until its drop arrives, never decides what fn sees, and a stale copy can't
// make every swap lose. A value that doesn't decode as T is an error, as in [Cache.Get], and so is a next
// encoding/json can't encode; both change nothing. It fails with [ErrContended] when concurrent writes keep winning,
// storing nothing, and with [ErrInvalidKey] or [ErrNotStarted] without calling the store.
func (c *Cache) Update[T any](ctx context.Context, key string,
	fn func(current T, ttl time.Duration, found bool) (next T, nextTTL time.Duration, write bool),
) (bool, error) {
	s, err := c.begin(key)
	if err != nil {
		return false, err
	}

	read := s

	if _, layered := s.(Layered); layered {
		read = c.under
	}

	wrote, err := c.swap(ctx, read, s, key, func(b []byte, ttl time.Duration) ([]byte, time.Duration, bool, error) {
		var current T

		if b != nil {
			var decodeErr error

			if current, decodeErr = decode[T](key, b); decodeErr != nil {
				return nil, 0, false, decodeErr
			}
		}

		next, nextTTL, write := fn(current, ttl, b != nil)

		switch {
		case !write, nextTTL <= 0 && b == nil:
			// Removing a missing key changes nothing, so it isn't a write.
			return nil, 0, false, nil
		case nextTTL <= 0:
			return nil, nextTTL, true, nil
		}

		value, encodeErr := encode(key, next)

		return value, nextTTL, true, encodeErr
	})

	switch {
	case err != nil:
		c.instr.count(ctx, opUpdate, outcomeError)

		return false, err
	case !wrote:
		c.instr.count(ctx, opUpdate, outcomeNotStored)

		return false, nil
	default:
		c.instr.count(ctx, opUpdate, outcomeStored)

		return true, nil
	}
}

// swap reads key and the lifetime it has left from read, nil and 0 when it holds no value, and when next asks to write,
// swaps the value it read for next's value, for next's lifetime, through write; a nil value from next removes key. It
// retries from the read when a concurrent write changes the value in between, up to swapRetries times, then fails with
// [ErrContended]. It reports whether it swapped: false when next declined. An error from next ends it, changing
// nothing.
func (c *Cache) swap(ctx context.Context, read, write Store, key string,
	next func(b []byte, ttl time.Duration) (value []byte, nextTTL time.Duration, ok bool, err error),
) (bool, error) {
	for range swapRetries + 1 {
		b, ttl, err := read.Get(ctx, key)
		if err != nil {
			return false, fmt.Errorf("getting cache key %s: %w", key, err)
		}

		value, nextTTL, ok, err := next(b, ttl)
		if err != nil {
			return false, err
		}

		if !ok {
			return false, nil
		}

		swapped, err := write.CompareAndSwap(ctx, key, b, value, nextTTL)
		if err != nil {
			return false, fmt.Errorf("swapping cache key %s: %w", key, err)
		}

		if swapped {
			return true, nil
		}
	}

	return false, fmt.Errorf("%w: %q", ErrContended, key)
}
