package httpratelimit_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpratelimit"
)

func TestDecisionsAreCountedByLimiter(t *testing.T) {
	t.Parallel()

	a := newApp(t)
	l := a.limiters(
		t,
		httpratelimit.Config{Default: httpratelimit.LimitConfig{Every: time.Minute, Burst: 1}},
		"login",
		"exports",
	)
	login, exports := limiter(t, l, "login"), limiter(t, l, "exports")

	a.start(t)

	assert.Equal(t, 1, allow(t, login, "203.0.113.7", 2))
	assert.Equal(t, 1, allow(t, exports, "203.0.113.7", 1))

	assert.Equal(t, map[string]int64{
		"login/allowed":   1,
		"login/limited":   1,
		"exports/allowed": 1,
	}, a.decisions(t))
}

func TestNoMeterProviderCountsNothing(t *testing.T) {
	t.Parallel()

	a := newApp(t)

	def, err := a.caches.Cache("memory")
	require.NoError(t, err)

	l, err := httpratelimit.New(httpratelimit.Settings{}, httpratelimit.Params{
		Lifecycle: a.lc,
		Declared:  []string{"login"},
		Cache:     def,
	})
	require.NoError(t, err)

	login := limiter(t, l, "login")

	a.start(t)

	assert.Equal(t, 1, allow(t, login, "203.0.113.7", 1))
	assert.Empty(t, a.decisions(t), "a limiter without a meter provider counts nothing")
}
