package httpproblem_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sikhlana/pkg/http/httpproblem"
)

func TestFromStatus(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"an error with a status", withStatus(http.StatusNotFound, errBase), http.StatusNotFound},
		{
			"a wrapped status",
			fmt.Errorf("creating order: %w", withStatus(http.StatusConflict, errBase)),
			http.StatusConflict,
		},
		{
			"the outer status wins",
			withStatus(http.StatusBadRequest, withStatus(http.StatusNotFound, errBase)),
			http.StatusBadRequest,
		},
		{"a plain error", errBase, http.StatusInternalServerError},
		{"a zero status", withStatus(0, errBase), http.StatusInternalServerError},
		{
			"a zero status hides a wrapped one",
			withStatus(0, withStatus(http.StatusNotFound, errBase)),
			http.StatusInternalServerError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := httpproblem.From(request(t, "/orders/123"), tt.err)

			assert.Equal(t, tt.want, d.Status)
			assert.Equal(t, http.StatusText(tt.want), d.Title)
		})
	}
}

func TestFromTitle(t *testing.T) {
	d := httpproblem.From(request(t, "/"), withStatus(http.StatusBadRequest, withTitle("Invalid order", errBase)))

	assert.Equal(t, "Invalid order", d.Title)
	assert.Equal(t, "bad_request", d.Code)
}

func TestFromDetail(t *testing.T) {
	t.Run("a plain error", func(t *testing.T) {
		d := httpproblem.From(request(t, "/"), errBase)

		assert.Equal(t, http.StatusInternalServerError, d.Status)
		assert.Equal(t, "Internal Server Error", d.Title)
		assert.Empty(t, d.Detail)
		assert.Empty(t, d.Extensions)
	})

	t.Run("a detail", func(t *testing.T) {
		d := httpproblem.From(
			request(t, "/"),
			withStatus(http.StatusNotFound, withDetail("order 123 was not found", errBase)),
		)

		assert.Equal(t, "order 123 was not found", d.Detail)
	})
}

func TestFromType(t *testing.T) {
	t.Run("a typed error", func(t *testing.T) {
		d := httpproblem.From(request(t, "/"), withType("https://example.com/problems/out-of-stock", errBase))

		assert.Equal(t, "https://example.com/problems/out-of-stock", d.Type)
	})

	t.Run("an untyped error", func(t *testing.T) {
		d := httpproblem.From(request(t, "/"), withStatus(http.StatusNotFound, errBase))

		assert.Equal(t, "about:blank", d.Type)
	})
}

func TestFromCode(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			"an error's own code",
			withStatus(http.StatusBadRequest, withCode("validation_failed", errBase)),
			"validation_failed",
		},
		{"a code from the status", withStatus(http.StatusNotFound, errBase), "not_found"},
		{"an unknown status", withStatus(599, errBase), ""},
		{
			"a typed error without a code",
			withType("https://example.com/problems/stale", withStatus(http.StatusConflict, errBase)),
			"conflict",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := httpproblem.From(request(t, "/"), tt.err)

			assert.Equal(t, tt.want, d.Code)
		})
	}
}

func TestFromInstance(t *testing.T) {
	tests := []struct {
		name   string
		target string
		err    error
		want   string
	}{
		{"from the request", "/orders/123?expand=items", errBase, "/orders/123"},
		{"an escaped path", "/files/My%20Doc", errBase, "/files/My%20Doc"},
		{
			"from the error",
			"/orders/123/retry",
			withInstance("/orders/123/attempts/7", errBase),
			"/orders/123/attempts/7",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := httpproblem.From(request(t, tt.target), tt.err)

			assert.Equal(t, tt.want, d.Instance)
		})
	}
}

func TestFromExtensions(t *testing.T) {
	own := map[string]any{"errors": []string{"name is required"}}

	d := httpproblem.From(request(t, "/"), withStatus(http.StatusBadRequest, withExtensions(own, errBase)))

	assert.Equal(t, own, d.Extensions)

	d.Extensions["trace_id"] = "abc"

	assert.NotContains(t, own, "trace_id", "From copies the error's members")
}
