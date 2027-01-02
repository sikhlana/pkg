package broadcast_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
)

func TestUnknownBackendFailsStartup(t *testing.T) {
	t.Parallel()

	err := buildErr(t, on(&hub{}, "kafka"))

	require.ErrorIs(t, err, broadcast.ErrUndeclared)
	assert.ErrorContains(t, err, `broadcast.backend "kafka" names no declared backend; declared: fake, local`)
}

func TestUnsetBackendWithOnlyLocalUsesLocal(t *testing.T) {
	t.Parallel()

	for name, opts := range map[string][]fx.Option{"no config": nil, "backend unset": {picking("")}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var got collector[string]

			r := start(t, append(opts,
				broadcast.Module,
				broadcast.ProvideLocal(),
				broadcast.ProvideRunner(),
				got.subscribe("cache.evict"),
			)...)

			require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
			assert.Equal(t, []string{"a"}, got.waitFor(t, 1))
			require.NoError(t, r.Receiver.HeartbeatCheck()(t.Context()), "it resolves to local")
		})
	}
}

func TestUnsetBackendWithSeveralRegisteredFailsStartup(t *testing.T) {
	t.Parallel()

	h := &hub{}
	err := buildErr(t,
		broadcast.Module,
		picking(""),
		broadcast.ProvideBackend("redis", h.factory),
		broadcast.ProvideBackend("http", h.factory),
	)

	require.ErrorIs(t, err, broadcast.ErrChoiceRequired)
	require.ErrorContains(t, err, "broadcast.backend is unset")
	assert.ErrorContains(t, err, "declared: http, redis")
}

func TestNoBackendFailsStartup(t *testing.T) {
	t.Parallel()

	for name, opts := range map[string][]fx.Option{"backend local": {picking("local")}, "no config": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := buildErr(t, append(opts, broadcast.Module)...)

			require.ErrorIs(t, err, broadcast.ErrNothingDeclared)
			assert.ErrorContains(t, err, "broadcast")
		})
	}
}

func TestBackendIsResolvedWithNothingInjected(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		opts []fx.Option
		want error
	}{
		"no backend":         {nil, broadcast.ErrNothingDeclared},
		"undeclared backend": {[]fx.Option{picking("kafka"), broadcast.ProvideLocal()}, broadcast.ErrUndeclared},
		"unset among two": {[]fx.Option{
			broadcast.ProvideLocal(), broadcast.ProvideBackend(fakeName, (&hub{}).factory),
		}, broadcast.ErrChoiceRequired},
		"a name twice": {[]fx.Option{
			picking("local"), broadcast.ProvideLocal(), broadcast.ProvideLocal(),
		}, broadcast.ErrDuplicateBackend},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			require.ErrorIs(t, unusedErr(tc.opts...), tc.want, "the app fails while it's built, with nothing injected")
		})
	}
}

func TestDuplicateBackendFailsStartup(t *testing.T) {
	t.Parallel()

	h := &hub{}
	err := buildErr(t, on(h, fakeName, broadcast.ProvideBackend(fakeName, h.factory)))

	require.ErrorIs(t, err, broadcast.ErrDuplicateBackend)
	assert.ErrorContains(t, err, `"fake"`)
}

func TestInvalidBackendNameFailsStartup(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "my:backend", "two words", "Redis", "redis.eu"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := buildErr(t, on(&hub{}, fakeName, broadcast.ProvideBackend(name, (&hub{}).factory)))

			require.ErrorIs(t, err, broadcast.ErrInvalidName)
			assert.ErrorContains(t, err, `"`+name+`"`)
		})
	}
}

func TestBackendConstructorOfAnotherShapeFailsStartup(t *testing.T) {
	t.Parallel()

	err := unusedErr(broadcast.ProvideBackend(fakeName, (&hub{}).backend))

	require.ErrorIs(t, err, broadcast.ErrInvalidBuild)
	assert.ErrorContains(t, err, `backend "fake"`)
}

func TestBothHalvesShareOneBackendAndNoOtherIsBuilt(t *testing.T) {
	t.Parallel()

	picked, other := &hub{}, &hub{}

	start(t, receiving(picked, fakeName, broadcast.ProvideBackend("other", other.factory)))

	assert.Equal(t, int32(1), picked.built.Load(), "the Broadcaster and the Receiver share one backend")
	assert.Equal(t, int32(1), picked.publishOpens.Load())
	assert.Equal(t, int32(1), picked.subOpens.Load())
	assert.Zero(t, other.built.Load())
}

func TestBackendNothingUsesIsNeverBuilt(t *testing.T) {
	t.Parallel()

	h := &hub{}

	require.NoError(t, unusedErr(broadcast.ProvideBackend(fakeName, h.factory)))
	assert.Zero(t, h.built.Load())
}

func TestBackendsOwnErrorFailsStartupUnderItsKey(t *testing.T) {
	t.Parallel()

	err := buildErr(t, broadcast.Module,
		broadcast.ProvideBackend(fakeName, func() func(struct{}) (broadcast.Backend, error) {
			return func(struct{}) (broadcast.Backend, error) { return nil, errBroken }
		}))

	require.ErrorIs(t, err, errBroken)
	assert.ErrorContains(t, err, "broadcast.fake: broken backend")
}

func TestLocalBackendRunsTheProcessesOwnSubscribers(t *testing.T) {
	t.Parallel()

	var got collector[string]

	h := &hub{}
	r := start(t, receiving(h, "local", got.subscribe("cache.evict")))

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	assert.Equal(t, []string{"a"}, got.waitFor(t, 1))
	assert.Zero(t, h.built.Load(), "nothing leaves the process")
	require.NoError(t, r.Receiver.HeartbeatCheck()(t.Context()))
}

func TestPublishHalfThatCantOpenFailsStartup(t *testing.T) {
	t.Parallel()

	err := buildErr(t, on(&hub{openPubErr: errBroken}, fakeName))

	require.ErrorIs(t, err, errBroken)
}

func TestSubscribeHalfThatCantOpenFailsStartup(t *testing.T) {
	t.Parallel()

	err := buildErr(t, receiving(&hub{openSubErr: errBroken}, fakeName))

	require.ErrorIs(t, err, errBroken)
}

func TestProvideBackendTakesAnnotations(t *testing.T) {
	t.Parallel()

	h := &hub{}

	var got string

	r := start(t,
		broadcast.Module,
		ignoring("cache.evict"),
		fx.Supply(fx.Annotate("from the tag", fx.ResultTags(`name:"backend:label"`))),
		broadcast.ProvideBackend("tagged", func(label string) func(struct{}) broadcast.Backend {
			got = label

			return h.factory()
		}, fx.ParamTags(`name:"backend:label"`)),
	)

	require.NoError(t, r.Sender.Broadcast(t.Context(), "cache.evict", "a"))
	assert.Equal(t, "from the tag", got)
	assert.Len(t, h.published(t), 1)
}

func TestProvideBackendAnnotationTaggingTheResultFails(t *testing.T) {
	t.Parallel()

	err := unusedErr(broadcast.ProvideBackend("tagged", (&hub{}).factory, fx.ResultTags(`name:"other"`)))

	assert.ErrorContains(t, err, "cannot apply more than one line of ResultTags")
}
