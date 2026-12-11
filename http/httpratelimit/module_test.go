package httpratelimit_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/http/httpratelimit"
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

func TestModule(t *testing.T) {
	t.Parallel()

	var h *loginHandler

	app := fxtest.New(t,
		cache.Module,
		httpratelimit.Module,
		fx.Supply(
			cache.Config{Default: "memory"},
			httpratelimit.Config{Limiters: map[string]httpratelimit.LimitConfig{
				"login": {Every: 12 * time.Second, Burst: 2},
			}},
		),
		fx.Provide(newLoginHandler),
		fx.Populate(&h),
	)

	_, err := h.limiter.Allow(t.Context(), "203.0.113.7")
	require.ErrorIs(t, err, cache.ErrNotStarted, "the cache instance opens with the app")

	app.RequireStart()
	defer app.RequireStop()

	assert.Equal(t, 2, allow(t, h.limiter, "203.0.113.7", 3))
}

func TestModuleUnknownStoreFailsStartup(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger,
		cache.Module,
		httpratelimit.Module,
		fx.Supply(cache.Config{Default: "memory"}, httpratelimit.Config{Store: "redis"}),
		fx.Provide(newLoginHandler),
		fx.Invoke(func(*loginHandler) {}),
	).Err()

	require.ErrorIs(t, err, cache.ErrUnknownName)
}
