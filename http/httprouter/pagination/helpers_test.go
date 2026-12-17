package pagination_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/crypt"
	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httpnegotiation/protobuf"
	"go.saifmahmud.name/pkg/http/httppagination"
	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// order is a row a test's queries return.
type order struct {
	ID int `json:"id"`
}

// orderKey is order's cursor key.
type orderKey struct {
	ID int `json:"id"`
}

// keyOf returns o's cursor key.
func keyOf(o order) orderKey {
	return orderKey(o)
}

// orders returns the orders with ids from to to, inclusive.
func orders(from, to int) []order {
	rows := make([]order, 0, max(to-from+1, 0))

	for id := from; id <= to; id++ {
		rows = append(rows, order{ID: id})
	}

	return rows
}

// problem is an RFC 9457 problem details body.
type problem struct {
	Status int    `json:"status"`
	Code   string `json:"code"`
}

// router builds a router serving h at GET /orders, with JSON, text and protobuf codecs and the struct validator.
func router(t *testing.T, h echo.HandlerFunc) *echo.Echo {
	t.Helper()

	structs, err := httpvalidation.NewStructValidator()
	require.NoError(t, err)

	e, err := httprouter.NewProvider(httprouter.ProviderParams{
		Logger:     slog.New(slog.DiscardHandler),
		Codecs:     []httpnegotiation.Codec{httpnegotiation.JSON{}, httpnegotiation.Text{}, protobuf.Codec{}},
		Validators: []httpvalidation.Validator{structs},
	})(httprouter.Spec{
		Config: httprouter.Config{Config: httpserver.Config{Host: "127.0.0.1", ShutdownTimeout: time.Second}},
	}, []httprouter.Handler{
		httprouter.RegisterFunc(func(g *echo.Group) {
			g.GET("/orders", h)
		}),
	})
	require.NoError(t, err)

	return e
}

// get serves GET target through e, with accept as the Accept header when it isn't empty.
func get(t *testing.T, e *echo.Echo, target, accept string) *httptest.ResponseRecorder {
	t.Helper()

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)

	if accept != "" {
		r.Header.Set(echo.HeaderAccept, accept)
	}

	w := httptest.NewRecorder()
	e.ServeHTTP(w, r)

	return w
}

// decodeOrders requires w to be a 200 JSON response and returns its orders.
func decodeOrders(t *testing.T, w *httptest.ResponseRecorder) []order {
	t.Helper()

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var rows []order

	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &rows))

	return rows
}

// requireProblem requires w to be a problem response with status and returns its body.
func requireProblem(t *testing.T, w *httptest.ResponseRecorder, status int) problem {
	t.Helper()

	require.Equal(t, status, w.Code, w.Body.String())
	assert.Equal(t, echo.MIMEApplicationProblemJSON, w.Header().Get(echo.HeaderContentType))

	var p problem

	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &p))

	return p
}

// requireNoPaginationHeaders requires h to hold none of the pagination headers.
func requireNoPaginationHeaders(t *testing.T, h http.Header) {
	t.Helper()

	for name := range h {
		assert.False(t, name == httppagination.HeaderLink || strings.HasPrefix(name, "Pagination-"), "header %s", name)
	}
}

// linksOf returns the targets of the Link header h holds, by relation.
func linksOf(t *testing.T, h http.Header) map[string]string {
	t.Helper()

	links := map[string]string{}
	header := h.Get(httppagination.HeaderLink)

	if header == "" {
		return links
	}

	for link := range strings.SplitSeq(header, ", ") {
		target, rel, ok := strings.Cut(link, `>; rel="`)
		require.True(t, ok, "malformed link %q", link)

		links[strings.TrimSuffix(rel, `"`)] = strings.TrimPrefix(target, "<")
	}

	return links
}

// newKeyring returns a crypt keyring over one literal key.
func newKeyring(t *testing.T) *crypt.Keyring {
	t.Helper()

	k, err := crypt.New(crypt.Params{
		Config: crypt.Config{Keys: []configvalue.Bytes{configvalue.Literal([]byte(strings.Repeat("k", 32)))}},
		Logger: slog.New(slog.DiscardHandler),
	})
	require.NoError(t, err)

	return k
}

// offsetRequest is an offset list request.
type offsetRequest struct {
	httppagination.OffsetQuery
}

// cursorRequest is a cursor list request.
type cursorRequest struct {
	httppagination.CursorQuery
}

// bindValid binds and validates c's request into req.
func bindValid(c *echo.Context, req any) error {
	if err := c.Bind(req); err != nil {
		return err
	}

	return c.ValidateCtx(req)
}
