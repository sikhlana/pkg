package pagination_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httppagination"
	"go.saifmahmud.name/pkg/http/httprouter/pagination"
)

// cursorStore is a cursor endpoint's keyset query over orders sorted by id, recording the pages it ran for.
type cursorStore struct {
	rows  []order
	pages []httppagination.CursorPage[orderKey]
}

// fetch reads up to page.FetchSize() rows from page's key: after it in id order, or, backwards, before it in reverse
// id order.
func (s *cursorStore) fetch(_ context.Context, page httppagination.CursorPage[orderKey]) ([]order, error) {
	s.pages = append(s.pages, page)

	key, after := page.Key()

	var rows []order

	switch {
	case !after:
		rows = s.rows
	case page.Backward():
		for _, o := range slices.Backward(s.rows) {
			if o.ID < key.ID {
				rows = append(rows, o)
			}
		}
	default:
		for _, o := range s.rows {
			if o.ID > key.ID {
				rows = append(rows, o)
			}
		}
	}

	return rows[:min(page.FetchSize(), len(rows))], nil
}

// cursorRouter builds a router serving s through Cursor with p.
func cursorRouter(t *testing.T, p pagination.Pages, s *cursorStore) *echo.Echo {
	t.Helper()

	return router(t, func(c *echo.Context) error {
		var req cursorRequest

		if err := bindValid(c, &req); err != nil {
			return err
		}

		return pagination.Cursor(c, p, req.CursorQuery, s.fetch, keyOf)
	})
}

// follow returns the request target of the link rel in h, resolved against /orders.
func follow(t *testing.T, h http.Header, rel string) string {
	t.Helper()

	ref, ok := linksOf(t, h)[rel]
	require.True(t, ok, "no %s link", rel)

	u, err := url.Parse(ref)
	require.NoError(t, err)

	return (&url.URL{Path: "/orders"}).ResolveReference(u).String()
}

func TestCursorWalksForwardAndBack(t *testing.T) {
	s := &cursorStore{rows: orders(1, 45)}
	e := cursorRouter(t, pagination.Pages{Keyring: newKeyring(t), DefaultSize: 20, MaxSize: 100}, s)

	first := get(t, e, "/orders?per_page=20", "")

	assert.Equal(t, orders(1, 20), decodeOrders(t, first))
	assert.NotEmpty(t, first.Header().Get(httppagination.HeaderNextCursor))
	assert.Empty(t, first.Header().Get(httppagination.HeaderPrevCursor))

	second := get(t, e, follow(t, first.Header(), "next"), "")

	assert.Equal(t, orders(21, 40), decodeOrders(t, second))
	assert.NotEmpty(t, second.Header().Get(httppagination.HeaderNextCursor))
	assert.NotEmpty(t, second.Header().Get(httppagination.HeaderPrevCursor))

	require.Len(t, s.pages, 2)
	key, after := s.pages[1].Key()
	assert.True(t, after)
	assert.Equal(t, orderKey{ID: 20}, key)
	assert.False(t, s.pages[1].Backward())

	back := get(t, e, follow(t, second.Header(), "prev"), "")

	assert.Equal(t, orders(1, 20), decodeOrders(t, back))
	require.Len(t, s.pages, 3)
	assert.True(t, s.pages[2].Backward())
}

func TestCursorPanicsOnUnusableSettings(t *testing.T) {
	tests := []struct {
		name  string
		pages pagination.Pages
		want  string
	}{
		{
			name:  "default above the cap",
			pages: pagination.Pages{Keyring: newKeyring(t), DefaultSize: 50, MaxSize: 20},
			want:  "pagination: Cursor: max page size 20 below default page size 50",
		},
		{
			name:  "no keyring",
			pages: pagination.Pages{DefaultSize: 20, MaxSize: 100},
			want:  "pagination: Cursor: nil keyring",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &cursorStore{rows: orders(1, 45)}
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/orders", nil)
			c := echo.New().NewContext(r, httptest.NewRecorder())

			assert.PanicsWithValue(t, tt.want, func() {
				_ = pagination.Cursor(c, tt.pages, httppagination.CursorQuery{}, s.fetch, keyOf)
			})

			requireProblem(t, get(t, cursorRouter(t, tt.pages, s), "/orders", ""), http.StatusInternalServerError)
			assert.Empty(t, s.pages, "fetch ran")
		})
	}
}

func TestCursorTamperedCursorIsInvalid(t *testing.T) {
	s := &cursorStore{rows: orders(1, 45)}
	e := cursorRouter(t, pagination.Pages{Keyring: newKeyring(t), DefaultSize: 20, MaxSize: 100}, s)

	next := get(t, e, "/orders", "").Header().Get(httppagination.HeaderNextCursor)
	require.NotEmpty(t, next)

	s.pages = nil
	// A character in the middle of the signature always changes its bytes; the last one may carry only padding bits.
	dot := strings.LastIndex(next, ".")
	i := dot + (len(next)-dot)/2
	swap := byte('A')

	if next[i] == swap {
		swap = 'B'
	}

	tampered := next[:i] + string(swap) + next[i+1:]

	w := get(t, e, "/orders?cursor="+url.QueryEscape(tampered), "")

	assert.Equal(t, "invalid_cursor", requireProblem(t, w, http.StatusBadRequest).Code)
	assert.Empty(t, s.pages, "fetch ran")
	requireNoPaginationHeaders(t, w.Header())
}
