package cache

import (
	"context"
	"time"

	"go.uber.org/fx"
)

// ProvideDiscard registers the discard store, which gives each instance that resolves to it a [Discard]. Its section
// is an empty struct.
func ProvideDiscard() fx.Option {
	return ProvideStore(discardName, func() func(string, struct{}) Store {
		return func(string, struct{}) Store { return Discard{} }
	})
}

// Discard is the store [ProvideDiscard] registers as discard: it keeps nothing. Every read misses, every write and
// removal succeeds, and a compare-and-swap reports success, so [Cache.Add] and [Cache.IncrementOrAdd] do too. Opening
// it does nothing.
type Discard struct{}

// Open does nothing.
func (Discard) Open(context.Context) error {
	return nil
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
