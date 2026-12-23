package precognition_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httprouter/precognition"
)

func TestRequested(t *testing.T) {
	for name, tc := range map[string]struct {
		header http.Header
		want   bool
	}{
		"true":      {header: http.Header{"Precognition": {"true"}}, want: true},
		"TRUE":      {header: http.Header{"Precognition": {"TRUE"}}},
		"false":     {header: http.Header{"Precognition": {"false"}}},
		"no header": {header: http.Header{}},
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/orders", http.NoBody)
			r.Header = tc.header

			assert.Equal(t, tc.want, precognition.Requested(r))
		})
	}
}

func TestIsPrecognitive(t *testing.T) {
	l := &lookups{}
	e := newRouter(t, structs(t, l), orders(create(&calls{}), nil))

	require.Equal(t, http.StatusNoContent, post(t, e, `{"name":"Ada","sku":"SKU-1"}`, precognitive()).Code)
	require.Equal(t, http.StatusCreated, post(t, e, `{"name":"Ada","sku":"SKU-1"}`, nil).Code)

	seen, ran := l.seen()

	assert.Equal(t, []bool{true, false}, seen, "the rule sees the marker only on the precognitive request")
	assert.Equal(t, 1, ran, "the lookup runs only for the normal request")
	assert.False(t, precognition.IsPrecognitive(t.Context()))
}
