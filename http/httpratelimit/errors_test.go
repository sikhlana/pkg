package httpratelimit_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/http/httpproblem"
	"go.saifmahmud.name/pkg/http/httpratelimit"
)

var _ httpproblem.Headerer = (*httpratelimit.LimitedError)(nil)

func TestLimitedErrorCarriesRetryAfter(t *testing.T) {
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
		h := (&httpratelimit.LimitedError{RetryAfter: tc.retryAfter}).Header()

		assert.Equal(t, http.Header{"Retry-After": {tc.want}}, h, tc.retryAfter)
	}
}
