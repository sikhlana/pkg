package pagination_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httppagination"
	"go.saifmahmud.name/pkg/http/httprouter/pagination"
)

// offsetStore is an offset endpoint's queries over a table of orders, recording the pages list ran for.
type offsetStore struct {
	rows    []order
	listErr error
	pages   []httppagination.Page
	counted bool
}

func (s *offsetStore) count(context.Context) (int, error) {
	s.counted = true

	return len(s.rows), nil
}

func (s *offsetStore) list(_ context.Context, page httppagination.Page) ([]order, error) {
	s.pages = append(s.pages, page)

	if s.listErr != nil {
		return nil, s.listErr
	}

	from := min(page.Offset(), len(s.rows))

	return s.rows[from:min(from+page.Limit(), len(s.rows))], nil
}

// offsetRouter builds a router serving s through Offset with p.
func offsetRouter(t *testing.T, p pagination.Pages, s *offsetStore) *echo.Echo {
	t.Helper()

	return router(t, func(c *echo.Context) error {
		var req offsetRequest

		if err := bindValid(c, &req); err != nil {
			return err
		}

		return pagination.Offset(c, p, req.OffsetQuery, s.count, s.list)
	})
}

// offsetPages returns an offset endpoint's settings.
func offsetPages() pagination.Pages {
	return pagination.Pages{DefaultSize: 20, MaxSize: 100}
}

func TestOffsetMiddlePage(t *testing.T) {
	s := &offsetStore{rows: orders(1, 45)}

	w := get(t, offsetRouter(t, offsetPages(), s), "/orders?page=2&per_page=20", "")

	assert.Equal(t, orders(21, 40), decodeOrders(t, w))
	require.Len(t, s.pages, 1)
	assert.Equal(t, httppagination.Page{Number: 2, Size: 20}, s.pages[0])
	assert.Equal(t, 20, s.pages[0].Offset())

	h := w.Header()
	assert.Equal(t, "2", h.Get(httppagination.HeaderPage))
	assert.Equal(t, "3", h.Get(httppagination.HeaderTotalPages))
	assert.Equal(t, "45", h.Get(httppagination.HeaderTotal))
	assert.Equal(t, "1", h.Get(httppagination.HeaderPrevPage))
	assert.Equal(t, "3", h.Get(httppagination.HeaderNextPage))
}

func TestOffsetDefaultsApplied(t *testing.T) {
	s := &offsetStore{rows: orders(1, 45)}

	w := get(t, offsetRouter(t, offsetPages(), s), "/orders", "")

	assert.Equal(t, orders(1, 20), decodeOrders(t, w))
	assert.Equal(t, []httppagination.Page{{Number: 1, Size: 20}}, s.pages)
}

func TestOffsetSkipsTheListPastTheLastPage(t *testing.T) {
	tests := []struct {
		name     string
		rows     []order
		target   string
		wantPrev string
	}{
		{name: "page past the last", rows: orders(1, 45), target: "/orders?page=9&per_page=20", wantPrev: "3"},
		{name: "nothing matches", rows: nil, target: "/orders"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &offsetStore{rows: tt.rows}

			w := get(t, offsetRouter(t, offsetPages(), s), tt.target, "")

			assert.JSONEq(t, "[]", w.Body.String())
			assert.Equal(t, http.StatusOK, w.Code)
			assert.Empty(t, s.pages, "list ran")
			assert.Equal(t, tt.wantPrev, w.Header().Get(httppagination.HeaderPrevPage))
			assert.Equal(t, strconv.Itoa(len(tt.rows)), w.Header().Get(httppagination.HeaderTotal))
		})
	}
}

func TestOffsetReturnsAListErrorWithoutHeaders(t *testing.T) {
	s := &offsetStore{rows: orders(1, 45), listErr: errors.New("connection reset")}

	w := get(t, offsetRouter(t, offsetPages(), s), "/orders", "")

	requireProblem(t, w, http.StatusInternalServerError)
	requireNoPaginationHeaders(t, w.Header())
}

func TestOffsetPanicsOnUnsetSizesBeforeCounting(t *testing.T) {
	s := &offsetStore{rows: orders(1, 45)}
	c := echo.New().
		NewContext(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/orders", nil), httptest.NewRecorder())

	assert.PanicsWithValue(t, "pagination: Offset: default page size 0 below 1", func() {
		_ = pagination.Offset(c, pagination.Pages{}, httppagination.OffsetQuery{}, s.count, s.list)
	})

	requireProblem(t, get(t, offsetRouter(t, pagination.Pages{}, s), "/orders", ""), http.StatusInternalServerError)
	assert.False(t, s.counted, "count ran")
	assert.Empty(t, s.pages, "list ran")
}

func TestOffsetReturnsARespondFailure(t *testing.T) {
	s := &offsetStore{rows: orders(1, 45)}

	w := get(t, offsetRouter(t, offsetPages(), s), "/orders", "image/png")

	assert.Equal(t, "not_acceptable", requireProblem(t, w, http.StatusNotAcceptable).Code)

	h := w.Header()
	assert.Equal(t, "1", h.Get(httppagination.HeaderPage))
	assert.Equal(t, "45", h.Get(httppagination.HeaderTotal))
	assert.NotEmpty(t, h.Get(httppagination.HeaderLink))
}
