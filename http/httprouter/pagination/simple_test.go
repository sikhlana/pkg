package pagination_test

import (
	"context"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/http/httppagination"
	"go.saifmahmud.name/pkg/http/httprouter/pagination"
)

// simpleStore is a simple endpoint's query returning fixed rows, recording the pages it ran for.
type simpleStore struct {
	rows  []order
	pages []httppagination.Page
}

func (s *simpleStore) list(_ context.Context, page httppagination.Page) ([]order, error) {
	s.pages = append(s.pages, page)

	return s.rows, nil
}

func TestSimple(t *testing.T) {
	tests := []struct {
		name     string
		returned []order
		wantNext string
	}{
		{name: "extra row present", returned: orders(1, 21), wantNext: "2"},
		{name: "exactly a page", returned: orders(1, 20)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &simpleStore{rows: tt.returned}

			e := router(t, func(c *echo.Context) error {
				var req offsetRequest

				if err := bindValid(c, &req); err != nil {
					return err
				}

				return pagination.Simple(c, offsetPages(), req.OffsetQuery, s.list)
			})

			w := get(t, e, "/orders?per_page=20", "")

			assert.Equal(t, orders(1, 20), decodeOrders(t, w))
			assert.Equal(t, []httppagination.Page{{Number: 1, Size: 20}}, s.pages)
			assert.Equal(t, 21, s.pages[0].FetchSize())
			assert.Equal(t, tt.wantNext, w.Header().Get(httppagination.HeaderNextPage))
			assert.Empty(t, w.Header().Get(httppagination.HeaderTotal))
		})
	}
}
