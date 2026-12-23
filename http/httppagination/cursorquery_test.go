package httppagination_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/crypt"
	"go.saifmahmud.name/pkg/http/httppagination"
	"go.saifmahmud.name/pkg/http/httpproblem"
)

func TestCursorQueryFirstPageDefaults(t *testing.T) {
	page, err := httppagination.CursorQuery{}.Resolve[orderKey](
		newRequest(t, "/orders"),
		newKeyring(t, key("a")),
		20,
		100,
	)
	require.NoError(t, err)

	assert.Equal(t, 20, page.Size)
	assert.Equal(t, 21, page.FetchSize())
	assert.False(t, page.Backward())

	_, ok := page.Key()
	assert.False(t, ok)
}

func TestCursorQueryResolvesItsCursor(t *testing.T) {
	k := newKeyring(t, key("a"))
	r := newRequest(t, "/orders?status=open")

	text, err := httppagination.EncodeCursor(t.Context(), k, httppagination.Scope(r.URL),
		httppagination.Cursor[orderKey]{Key: at(7), Backward: true})
	require.NoError(t, err)

	page, err := httppagination.CursorQuery{Cursor: text, PerPage: new(5)}.Resolve[orderKey](r, k, 20, 100)
	require.NoError(t, err)

	got, ok := page.Key()
	require.True(t, ok)
	assert.Equal(t, at(7), got)
	assert.True(t, page.Backward())
	assert.Equal(t, 5, page.Size)
}

func TestCursorQueryValidation(t *testing.T) {
	q := httppagination.CursorQuery{PerPage: new(0)}

	field, rule, param := failure(t, validate(&q))

	assert.Equal(t, "per_page", field)
	assert.Equal(t, "gte", rule)
	assert.Equal(t, "1", param)
	assert.NoError(t, validate(&httppagination.CursorQuery{Cursor: "abc"}))
}

func TestCursorQueryAboveCap(t *testing.T) {
	_, err := httppagination.CursorQuery{PerPage: new(500)}.Resolve[orderKey](
		newRequest(t, "/orders"), newKeyring(t, key("a")), 20, 100)

	require.ErrorIs(t, err, httppagination.ErrPerPageTooLarge)

	rec := render(t, err)

	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Equal(
		t,
		[]fieldEntry{{Path: []string{"per_page"}, In: "query", Rule: "lte", Param: "100"}},
		decodeProblem(t, rec).Errors,
	)
	assert.JSONEq(t, `[{"path":["per_page"],"in":"query","rule":"lte","param":"100"}]`, rawErrors(t, rec))
}

func TestCursorQueryInvalidCursor(t *testing.T) {
	k := newKeyring(t, key("a"))
	issued := newRequest(t, "/orders?status=open")

	text := encodeWith(t, k, issued)

	tampered := []byte(text)
	tampered[len(tampered)/2] ^= 1

	tests := []struct {
		name   string
		target string
		cursor string
	}{
		{name: "tampered", target: "/orders?status=open", cursor: string(tampered)},
		{name: "another listing", target: "/orders?status=closed", cursor: text},
		{name: "not a cursor", target: "/orders?status=open", cursor: "not-a-cursor"},
		{name: "another key", target: "/orders?status=open", cursor: encodeWith(t, newKeyring(t, key("b")), issued)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := httppagination.CursorQuery{Cursor: tt.cursor}.Resolve[orderKey](
				newRequest(t, tt.target),
				k,
				20,
				100,
			)

			require.ErrorIs(t, err, httppagination.ErrInvalidCursor)

			status, ok := errors.AsType[httpproblem.StatusCoder](err)
			require.True(t, ok)
			assert.Equal(t, http.StatusBadRequest, status.StatusCode())

			coder, ok := errors.AsType[httpproblem.Coder](err)
			require.True(t, ok)
			assert.Equal(t, "invalid_cursor", coder.Code())

			rec := render(t, err)

			require.Equal(t, http.StatusBadRequest, rec.Code)

			p := decodeProblem(t, rec)

			assert.Equal(t, "invalid_cursor", p.Code)
			assert.Empty(t, p.Errors)
		})
	}
}

// encodeWith signs a cursor at 7 for r's scope with k.
func encodeWith(t *testing.T, k *crypt.Keyring, r *http.Request) string {
	t.Helper()

	text, err := httppagination.EncodeCursor(t.Context(), k, httppagination.Scope(r.URL),
		httppagination.Cursor[orderKey]{Key: at(7)})
	require.NoError(t, err)

	return text
}
