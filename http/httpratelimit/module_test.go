package httpratelimit_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpratelimit"
	"go.saifmahmud.name/pkg/testing/cachetest"
)

// loginHandler stands in for a handler that guards its routes with the login limiter.
type loginHandler struct {
	limiter *httpratelimit.Limiter
}

// loginHandlerParams is newLoginHandler's input.
type loginHandlerParams struct {
	fx.In

	Limiters *httpratelimit.Limiters
}

// newLoginHandler asks for the login limiter while the graph is built, as a handler's constructor does.
func newLoginHandler(p loginHandlerParams) (*loginHandler, error) {
	limiter, err := p.Limiters.Limiter("login")
	if err != nil {
		return nil, err
	}

	return &loginHandler{limiter: limiter}, nil
}

// cacheOptions lists cache's Module with the memory store and the instances names, each resolving to memory.
func cacheOptions(names ...string) fx.Option {
	opts := []fx.Option{cache.Module, cache.ProvideMemory()}

	for _, name := range names {
		opts = append(opts, cache.ProvideInstance(name))
	}

	return fx.Options(opts...)
}

func TestModule(t *testing.T) {
	t.Parallel()

	var h *loginHandler

	app := fxtest.New(t,
		cacheOptions("sessions"),
		httpratelimit.Module,
		httpratelimit.DeclareLimiter("login"),
		fx.Supply(httpratelimit.Config{Limiters: map[string]httpratelimit.LimitConfig{
			"login": {Every: 12 * time.Second, Burst: 2},
		}}),
		fx.Provide(newLoginHandler),
		fx.Populate(&h),
	)

	_, err := h.limiter.Allow(t.Context(), "203.0.113.7")
	require.ErrorIs(t, err, cache.ErrNotStarted, "the cache instance opens with the app")

	app.RequireStart()
	defer app.RequireStop()

	assert.Equal(t, 2, allow(t, h.limiter, "203.0.113.7", 3))
}

func TestModuleKeepsBucketsInTheDefaultCacheAsProvided(t *testing.T) {
	t.Parallel()

	fake := cachetest.New(t)

	var h *loginHandler

	app := fxtest.New(t,
		cacheOptions("sessions"),
		fake.Option(),
		httpratelimit.Module,
		httpratelimit.DeclareLimiter("login"),
		fx.Supply(httpratelimit.Config{}),
		fx.Provide(newLoginHandler),
		fx.Populate(&h),
	)

	app.RequireStart()
	defer app.RequireStop()

	errDown := errors.New("cache down")

	fake.Fail(errDown)

	_, err := h.limiter.Allow(t.Context(), "203.0.113.7")
	require.ErrorIs(t, err, errDown, "the buckets live in the double replacing the default cache")
}

func TestModuleKeepsBucketsInTheInstanceTheStoreSettingNames(t *testing.T) {
	t.Parallel()

	var (
		h      *loginHandler
		caches *cache.Caches
	)

	app := fxtest.New(t,
		cacheOptions("sessions", "limiter"),
		cache.WithSettings(cache.Settings{Default: "sessions"}),
		httpratelimit.Module,
		httpratelimit.WithSettings(httpratelimit.Settings{Store: "limiter"}),
		httpratelimit.DeclareLimiter("login"),
		fx.Supply(httpratelimit.Config{Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 1}}),
		fx.Provide(newLoginHandler),
		fx.Populate(&h, &caches),
	)

	sessions, err := caches.Cache("sessions")
	require.NoError(t, err)

	app.RequireStart()
	defer app.RequireStop()

	assert.Equal(t, 1, allow(t, h.limiter, "203.0.113.7", 1))

	require.NoError(t, sessions.Flush(t.Context()))
	assert.Equal(t, 0, allow(t, h.limiter, "203.0.113.7", 1), "the bucket lives in limiter, not in sessions")
}

func TestModuleUndeclaredStoreFailsStartup(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger,
		cacheOptions("sessions", "limiter"),
		cache.WithSettings(cache.Settings{Default: "sessions"}),
		httpratelimit.Module,
		httpratelimit.WithSettings(httpratelimit.Settings{Store: "ratelimit"}),
		httpratelimit.DeclareLimiter("login"),
		fx.Supply(httpratelimit.Config{}),
		fx.Provide(newLoginHandler),
		fx.Invoke(func(*loginHandler) {}),
	).Err()

	require.ErrorIs(t, err, httpratelimit.ErrUndeclared)
	assert.Contains(t, err.Error(), "declared: limiter, sessions")
}

func TestModuleUndeclaredStoreFailsStartupWithoutAHandler(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger,
		cacheOptions("sessions", "limiter"),
		cache.WithSettings(cache.Settings{Default: "sessions"}),
		httpratelimit.Module,
		httpratelimit.WithSettings(httpratelimit.Settings{Store: "ratelimit"}),
		httpratelimit.DeclareLimiter("login"),
		fx.Supply(httpratelimit.Config{}),
	).Err()

	require.ErrorIs(t, err, httpratelimit.ErrUndeclared, "no handler asks for a limiter")
	assert.Contains(t, err.Error(), `checking httpratelimit's Settings.Store`)
	assert.Contains(t, err.Error(), `no instance "ratelimit" is declared; declared: limiter, sessions`)
}

func TestModuleMisspeltEntryFailsStartup(t *testing.T) {
	t.Parallel()

	var built bool

	err := fx.New(fx.NopLogger,
		cacheOptions("sessions"),
		httpratelimit.Module,
		httpratelimit.DeclareLimiter("login"),
		fx.Supply(httpratelimit.Config{Limiters: map[string]httpratelimit.LimitConfig{"lgoin": {Burst: 5}}}),
		fx.Invoke(func(*httpratelimit.Limiters) { built = true }),
	).Err()

	require.ErrorIs(t, err, httpratelimit.ErrUndeclared)
	assert.Contains(t, err.Error(), "limiters.lgoin")
	assert.Contains(t, err.Error(), "declared: login")
	assert.False(t, built, "the check fails before anything is built")
}

func TestModuleDeclaringAnInvalidNameFailsStartup(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"Login", "login.v2", ""} {
		err := fx.New(fx.NopLogger,
			cacheOptions("sessions"),
			httpratelimit.Module,
			httpratelimit.DeclareLimiter(name),
			fx.Supply(httpratelimit.Config{}),
		).Err()

		require.ErrorIs(t, err, httpratelimit.ErrInvalidName, "name %q", name)
	}
}

func TestModuleUndeclaredLimiterFailsTheHandler(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger,
		cacheOptions("sessions"),
		httpratelimit.Module,
		httpratelimit.DeclareLimiter("exports"),
		fx.Supply(httpratelimit.Config{}),
		fx.Provide(newLoginHandler),
		fx.Invoke(func(*loginHandler) {}),
	).Err()

	require.ErrorIs(t, err, httpratelimit.ErrUndeclared)
	assert.Contains(t, err.Error(), "declared: exports")
}

func TestConfigHasNoStoreKey(t *testing.T) {
	t.Parallel()

	var keys []string

	for f := range reflect.TypeFor[httpratelimit.Config]().Fields() {
		if key, ok := configvalidator.KeySegment(f); ok {
			keys = append(keys, key)
		}
	}

	assert.ElementsMatch(t, []string{"default", "limiters"}, keys,
		"a store key in the ratelimit section fails at load as unknown")
}
