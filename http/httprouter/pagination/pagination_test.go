package pagination_test

import (
	"net/http"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httprouter/pagination"
)

// bound builds a router binding and validating each request into a new T, recorded in got.
func bound[T any](t *testing.T, got *T) *echo.Echo {
	t.Helper()

	return router(t, func(c *echo.Context) error {
		var req T

		if err := bindValid(c, &req); err != nil {
			return err
		}

		*got = req

		return c.NoContent(http.StatusNoContent)
	})
}

func TestBindOffsetQuery(t *testing.T) {
	var got offsetRequest

	e := bound(t, &got)

	require.Equal(t, http.StatusNoContent, get(t, e, "/orders", "").Code)
	assert.Nil(t, got.Page)
	assert.Nil(t, got.PerPage)

	require.Equal(t, http.StatusNoContent, get(t, e, "/orders?page=3&per_page=25", "").Code)
	require.NotNil(t, got.Page)
	require.NotNil(t, got.PerPage)
	assert.Equal(t, 3, *got.Page)
	assert.Equal(t, 25, *got.PerPage)

	w := get(t, e, "/orders?per_page=0", "")
	assert.Equal(t, "validation_failed", requireProblem(t, w, http.StatusUnprocessableEntity).Code)
}

func TestBindCursorQuery(t *testing.T) {
	var got cursorRequest

	e := bound(t, &got)

	require.Equal(t, http.StatusNoContent, get(t, e, "/orders", "").Code)
	assert.Empty(t, got.Cursor)
	assert.Nil(t, got.PerPage)

	require.Equal(t, http.StatusNoContent, get(t, e, "/orders?cursor=abc&per_page=25", "").Code)
	assert.Equal(t, "abc", got.Cursor)
	require.NotNil(t, got.PerPage)
	assert.Equal(t, 25, *got.PerPage)

	w := get(t, e, "/orders?per_page=0", "")
	assert.Equal(t, "validation_failed", requireProblem(t, w, http.StatusUnprocessableEntity).Code)
}

func TestPageSizeAboveTheCapRunsNoQuery(t *testing.T) {
	cursors := &cursorStore{rows: orders(1, 45)}
	offsets := &offsetStore{rows: orders(1, 45)}

	routers := map[string]*echo.Echo{
		"cursor": cursorRouter(t, pagination.Pages{Keyring: newKeyring(t), DefaultSize: 20, MaxSize: 100}, cursors),
		"offset": offsetRouter(t, offsetPages(), offsets),
	}

	for name, e := range routers {
		t.Run(name, func(t *testing.T) {
			w := get(t, e, "/orders?per_page=101", "")

			assert.Equal(t, "validation_failed", requireProblem(t, w, http.StatusUnprocessableEntity).Code)
			requireNoPaginationHeaders(t, w.Header())
		})
	}

	assert.Empty(t, cursors.pages, "fetch ran")
	assert.False(t, offsets.counted, "count ran")
	assert.Empty(t, offsets.pages, "list ran")
}
