package broadcast_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
)

func TestUnknownModeFailsStartup(t *testing.T) {
	t.Parallel()

	err := buildErr(t, on(&hub{}, broadcast.Config{Mode: "kafka"}))

	require.ErrorIs(t, err, broadcast.ErrUnknownMode)
	assert.Contains(t, err.Error(), `"kafka"`)
	assert.Contains(t, err.Error(), "fake, local")
}

func TestEmptyModeFailsStartup(t *testing.T) {
	t.Parallel()

	err := buildErr(t, broadcast.Module, fx.Supply(broadcast.Config{}))

	require.ErrorIs(t, err, broadcast.ErrUnknownMode)
}

func TestDuplicateBackendFailsStartup(t *testing.T) {
	t.Parallel()

	h := &hub{}
	err := buildErr(t, on(h, broadcast.Config{}, broadcast.ProvideBackend(fakeMode, h.backend)))

	require.ErrorIs(t, err, broadcast.ErrDuplicateBackend)
	assert.Contains(t, err.Error(), `"fake"`)
}

func TestInvalidBackendNameFailsStartup(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "my:backend", "two words"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := buildErr(t, on(&hub{}, broadcast.Config{}, broadcast.ProvideBackend(name, (&hub{}).backend)))

			require.ErrorIs(t, err, broadcast.ErrInvalidName)
			assert.Contains(t, err.Error(), `"`+name+`"`)
		})
	}
}

func TestUnselectedBackendIsBuiltButNeverOpened(t *testing.T) {
	t.Parallel()

	selected, unselected := &hub{}, &hub{}

	start(t, receiving(selected, broadcast.Config{}, broadcast.ProvideBackend("other", unselected.backend)))

	assert.Equal(t, int32(1), unselected.built.Load())
	assert.Zero(t, unselected.publishOpens.Load())
	assert.Zero(t, unselected.subOpens.Load())
	assert.Equal(t, int32(1), selected.publishOpens.Load())
	assert.Equal(t, int32(1), selected.subOpens.Load())
}

func TestLocalBackendRunsTheProcessesOwnSubscribers(t *testing.T) {
	t.Parallel()

	var got collector[string]

	h := &hub{}
	r := start(t, receiving(h, broadcast.Config{Mode: "local"}, got.subscribe("cache.evict")))

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	assert.Equal(t, []string{"a"}, got.waitFor(t, 1))
	assert.Zero(t, h.publishOpens.Load(), "nothing leaves the process")
	require.NoError(t, r.Receiver.HeartbeatCheck()(t.Context()))
}

func TestPublishHalfThatCantOpenFailsStartup(t *testing.T) {
	t.Parallel()

	err := buildErr(t, on(&hub{openPubErr: errBroken}, broadcast.Config{}))

	require.ErrorIs(t, err, errBroken)
}

func TestSubscribeHalfThatCantOpenFailsStartup(t *testing.T) {
	t.Parallel()

	err := buildErr(t, receiving(&hub{openSubErr: errBroken}, broadcast.Config{}))

	require.ErrorIs(t, err, errBroken)
}

func TestProvideBackendTakesAnnotations(t *testing.T) {
	t.Parallel()

	h := &hub{}

	var got string

	r := start(t,
		broadcast.Module,
		fx.Supply(broadcast.Config{Mode: "tagged"}),
		fx.Supply(fx.Annotate("from the tag", fx.ResultTags(`name:"backend:label"`))),
		broadcast.ProvideBackend("tagged", func(label string) broadcast.Backend {
			got = label

			return h.backend()
		}, fx.ParamTags(`name:"backend:label"`)),
	)

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	assert.Equal(t, "from the tag", got)
	assert.Len(t, h.published(t), 1)
}

func TestProvideBackendAnnotationRepeatingItsOwnFails(t *testing.T) {
	t.Parallel()

	err := buildErr(t,
		broadcast.Module,
		fx.Supply(broadcast.Config{Mode: "tagged"}),
		broadcast.ProvideBackend("tagged", (&hub{}).backend, fx.ResultTags(`name:"other"`)),
	)

	require.Error(t, err)
}
