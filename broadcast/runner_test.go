package broadcast_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/kernelrun"
)

func TestRunnerUnderKernelrun(t *testing.T) {
	t.Parallel()

	var got collector[string]

	h := &hub{}
	err := kernelrun.Run(t.Context(), kernelrun.Options{StopTimeout: 5 * time.Second},
		fx.NopLogger,
		receiving(h, broadcast.Config{}, got.subscribe("cache.evict")),
		kernelrun.ProvideRunner("probe", func(s broadcast.Sender, r *broadcast.Receiver) kernelrun.Func {
			return func(ctx context.Context) error {
				check := r.Check()

				for check(ctx) != nil {
					time.Sleep(time.Millisecond)
				}

				if err := s.Broadcast(ctx, "cache.evict", "k"); err != nil {
					return err
				}

				for len(got.values()) == 0 {
					time.Sleep(time.Millisecond)
				}

				return nil
			}
		}),
	)

	require.NoError(t, err)
	assert.Equal(t, []string{"k"}, got.values())
	assert.Equal(t, int32(1), h.subOpens.Load())

	h.mu.Lock()
	defer h.mu.Unlock()

	assert.Empty(t, h.subs, "the subscribe half closed with the app")
}

func TestRunnerName(t *testing.T) {
	t.Parallel()

	a := build(t, receiving(&hub{}, broadcast.Config{}))

	require.Len(t, a.runners, 1)
	assert.Equal(t, broadcast.DefaultRunnerName, a.runners[0].Name)
}
