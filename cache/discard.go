package cache

import (
	"context"
	"time"
)

// Discard is the connector [Module] registers as discard: a store that keeps nothing. Every read misses, every write
// and removal succeeds, and a compare-and-swap reports success, so [Cache.Add] and [Cache.IncrementOrAdd] do too. It's
// its own [Store].
type Discard struct{}

// Open returns d.
func (d Discard) Open(context.Context) (Store, error) {
	return d, nil
}

// Get reports key missing.
func (Discard) Get(context.Context, string) ([]byte, time.Duration, error) {
	return nil, 0, nil
}

// Put keeps nothing.
func (Discard) Put(context.Context, string, []byte, time.Duration) error {
	return nil
}

// CompareAndSwap keeps nothing and reports success.
func (Discard) CompareAndSwap(context.Context, string, []byte, []byte, time.Duration) (bool, error) {
	return true, nil
}

// Increment reports key missing.
func (Discard) Increment(context.Context, string, int64) (int64, bool, error) {
	return 0, false, nil
}

// Forget does nothing.
func (Discard) Forget(context.Context, string) error {
	return nil
}

// Flush does nothing.
func (Discard) Flush(context.Context) error {
	return nil
}

// Close does nothing.
func (Discard) Close(context.Context) error {
	return nil
}
