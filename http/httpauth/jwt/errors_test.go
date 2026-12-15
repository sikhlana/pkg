package jwt_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpauth/jwt"
	"go.saifmahmud.name/pkg/http/httpproblem"
)

var (
	_ httpproblem.StatusCoder = (*jwt.UnavailableError)(nil)
	_ httpproblem.Detailer    = (*jwt.UnavailableError)(nil)
	_ httpproblem.Headerer    = (*jwt.UnavailableError)(nil)
)

func TestUnavailableErrorCarriesRetryAfter(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		retryAfter time.Duration
		want       string
	}{
		{retryAfter: 2500 * time.Millisecond, want: "3"},
		{retryAfter: 2 * time.Second, want: "2"},
		{retryAfter: time.Millisecond, want: "1"},
		{retryAfter: 0, want: "1"},
		{retryAfter: -time.Second, want: "1"},
	} {
		h := (&jwt.UnavailableError{Issuer: "auth", RetryAfter: tc.retryAfter}).Header()

		assert.Equal(t, http.Header{"Retry-After": {tc.want}}, h, tc.retryAfter)
	}
}

func TestUnavailableErrorNamesTheIssuerOnlyInItsMessage(t *testing.T) {
	t.Parallel()

	err := &jwt.UnavailableError{Issuer: "auth", RetryAfter: time.Second}

	require.ErrorIs(t, err, jwt.ErrUnavailable)
	assert.Contains(t, err.Error(), "auth")
	assert.NotContains(t, err.Detail(), "auth")
	assert.Equal(t, http.StatusServiceUnavailable, err.StatusCode())
}
