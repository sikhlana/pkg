package httpauth_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/http/httpauth"
)

// principal is the consumer's own type a test's authenticators return.
type principal struct {
	UserID int
}

// otherPrincipal is a second principal type, with the same shape, that must never collide with principal.
type otherPrincipal struct {
	UserID int
}

func TestContextRoundTrip(t *testing.T) {
	t.Parallel()

	ctx := httpauth.NewContext(t.Context(), principal{UserID: 42})

	got, ok := httpauth.FromContext[principal](ctx)

	assert.True(t, ok)
	assert.Equal(t, principal{UserID: 42}, got)
}

func TestContextAnotherTypeIsAbsent(t *testing.T) {
	t.Parallel()

	ctx := httpauth.NewContext(t.Context(), principal{UserID: 42})

	got, ok := httpauth.FromContext[otherPrincipal](ctx)

	assert.False(t, ok, "a type no guard put there is absent")
	assert.Zero(t, got)

	_, ok = httpauth.FromContext[principal](t.Context())
	assert.False(t, ok, "a context no guard touched holds nothing")
}
