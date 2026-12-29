package telemetry_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/telemetry"
)

func TestFlushContext(t *testing.T) {
	t.Parallel()

	t.Run("ends after three quarters of the time left", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()

			// The time left counts, not the time ctx was given.
			time.Sleep(4 * time.Second)

			flushCtx, cancelFlush := telemetry.FlushContext(ctx)
			defer cancelFlush()

			began := time.Now()

			<-flushCtx.Done()

			assert.Equal(t, 12*time.Second, time.Since(began))
			assert.NoError(t, ctx.Err(), "time is left for what stops next")
		})
	})

	t.Run("ends with a context that has no deadline", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		flushCtx, cancelFlush := telemetry.FlushContext(ctx)
		defer cancelFlush()

		_, ok := flushCtx.Deadline()
		assert.False(t, ok)
		require.NoError(t, flushCtx.Err())

		cancel()

		assert.ErrorIs(t, flushCtx.Err(), context.Canceled)
	})
}
