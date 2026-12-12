package httppagination_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/crypt"
	"go.saifmahmud.name/pkg/http/httppagination"
	"go.saifmahmud.name/pkg/http/httpproblem"
)

// order is a row of the end-to-end test's in-memory table.
type order struct {
	ID     int    `json:"id"`
	Status string `json:"status"`
}

// orders is the in-memory table: 23 orders, every third one closed, sorted by ID.
func orders() []order {
	rows := make([]order, 0, 23)

	for id := 1; id <= 23; id++ {
		status := "open"

		if id%3 == 0 {
			status = "closed"
		}

		rows = append(rows, order{ID: id, Status: status})
	}

	return rows
}

// filtered returns the orders with status, or every order when status is empty.
func filtered(status string) []order {
	return slices.DeleteFunc(orders(), func(o order) bool { return status != "" && o.Status != status })
}

// ordersHandler serves an offset listing at /offset and a cursor listing at /cursor, both filtered by status,
// defaulting to 5 items and capped at 10, over plain net/http, rendering failures through http/httpproblem. reads
// counts the requests that got as far as reading rows.
type ordersHandler struct {
	keyring  *crypt.Keyring
	problems *httpproblem.Writer
	reads    *atomic.Int64
}

// newServer serves an ordersHandler signing with k, returning the server and the handler.
func newServer(t *testing.T, k *crypt.Keyring) (*httptest.Server, ordersHandler) {
	t.Helper()

	h := ordersHandler{keyring: k, problems: httpproblem.NewWriter(), reads: &atomic.Int64{}}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /offset", h.offset)
	mux.HandleFunc("GET /cursor", h.cursor)

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return srv, h
}

func (h ordersHandler) offset(w http.ResponseWriter, r *http.Request) {
	q, err := parseOffset(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	page, err := q.Resolve(5, 10)
	if err != nil {
		h.problems.WriteError(w, r, err)

		return
	}

	h.reads.Add(1)

	rows := filtered(r.URL.Query().Get("status"))
	from := min(page.Offset(), len(rows))
	p := httppagination.NewPaginator(rows[from:min(from+page.Limit(), len(rows))], len(rows), page)

	p.WriteHeaders(w.Header(), r.URL)
	writeJSON(w, p.Items())
}

func (h ordersHandler) cursor(w http.ResponseWriter, r *http.Request) {
	q, err := parseCursor(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	page, err := q.Resolve[int](r, h.keyring, 5, 10)
	if err != nil {
		h.problems.WriteError(w, r, err)

		return
	}

	h.reads.Add(1)

	rows := filtered(r.URL.Query().Get("status"))
	after, ok := page.Key()

	switch {
	case page.Backward():
		rows = slices.DeleteFunc(rows, func(o order) bool { return o.ID >= after })
		slices.Reverse(rows)
	case ok:
		rows = slices.DeleteFunc(rows, func(o order) bool { return o.ID <= after })
	}

	rows = rows[:min(len(rows), page.FetchSize())]

	p, err := httppagination.NewCursorPaginator(r.Context(), rows, page, func(o order) int { return o.ID })
	if err != nil {
		h.problems.WriteError(w, r, err)

		return
	}

	p.WriteHeaders(w.Header(), r.URL)
	writeJSON(w, p.Items())
}

// writeJSON writes v as a JSON body.
func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")

	_ = json.NewEncoder(w).Encode(v) //nolint:errchkjson // A slice of plain structs always encodes.
}

// fetchPage requests ref, resolved against base, and returns the IDs in its body, which must be a bare list, and
// its links by relation.
func fetchPage(t *testing.T, srv *httptest.Server, base *url.URL, ref string) ([]int, map[string]string, *url.URL) {
	t.Helper()

	target := base.ResolveReference(mustURL(t, ref))

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target.String(), nil)
	require.NoError(t, err)

	resp, err := srv.Client().Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

	var items []order

	require.NoError(t, json.Unmarshal(body, &items), "the body isn't a bare list: %s", body)

	ids := make([]int, len(items))

	for i, o := range items {
		ids[i] = o.ID
	}

	return ids, linksOf(t, resp.Header), target
}

// walk follows rel links from ref until a page has none, returning each page's IDs and the last page's URL.
func walk(t *testing.T, srv *httptest.Server, ref, rel string) ([][]int, *url.URL) {
	t.Helper()

	base := mustURL(t, srv.URL)

	var pages [][]int

	for range 20 {
		ids, links, at := fetchPage(t, srv, base, ref)

		pages = append(pages, ids)
		base = at

		next, ok := links[rel]

		if !ok {
			return pages, at
		}

		ref = next
	}

	require.FailNow(t, "too many pages")

	return nil, nil
}

func TestEndToEnd(t *testing.T) {
	srv, _ := newServer(t, newKeyring(t, key("a")))

	open := []int{1, 2, 4, 5, 7, 8, 10, 11, 13, 14, 16, 17, 19, 20, 22, 23}
	forward := [][]int{open[0:5], open[5:10], open[10:15], open[15:16]}

	for _, path := range []string{"/offset", "/cursor"} {
		t.Run(path, func(t *testing.T) {
			pages, last := walk(t, srv, path+"?status=open", "next")

			assert.Equal(t, forward, pages)

			back, _ := walk(t, srv, last.RequestURI(), "prev")

			slices.Reverse(back)

			assert.Equal(t, forward, back)
		})
	}
}

func TestEndToEndChangingPageSize(t *testing.T) {
	srv, _ := newServer(t, newKeyring(t, key("a")))

	base := mustURL(t, srv.URL)

	_, links, at := fetchPage(t, srv, base, "/cursor?status=open&per_page=2")

	next := at.ResolveReference(mustURL(t, links["next"])).Query()
	next.Set("per_page", "4")

	ids, _, _ := fetchPage(t, srv, at, "?"+next.Encode())

	assert.Equal(t, []int{4, 5, 7, 8}, ids)
}

// fetchProblem requests ref against srv and returns the problem it answers with.
func fetchProblem(t *testing.T, srv *httptest.Server, ref string) problem {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+ref, nil)
	require.NoError(t, err)

	resp, err := srv.Client().Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	require.Equal(t, "application/problem+json", resp.Header.Get("Content-Type"))

	var p problem

	require.NoError(t, json.NewDecoder(resp.Body).Decode(&p))

	return p
}

func TestEndToEndFailuresReadNoRows(t *testing.T) {
	srv, h := newServer(t, newKeyring(t, key("a")))

	_, links, _ := fetchPage(t, srv, mustURL(t, srv.URL), "/cursor?status=open")
	cursor := mustURL(t, links["next"]).Query().Get("cursor")

	h.reads.Store(0)

	tests := []struct {
		ref    string
		status int
		code   string
	}{
		{ref: "/offset?per_page=11", status: http.StatusUnprocessableEntity, code: "validation_failed"},
		{ref: "/cursor?per_page=11", status: http.StatusUnprocessableEntity, code: "validation_failed"},
		{ref: "/cursor?status=closed&cursor=" + cursor, status: http.StatusBadRequest, code: "invalid_cursor"},
		{ref: "/cursor?status=open&cursor=" + cursor + "x", status: http.StatusBadRequest, code: "invalid_cursor"},
	}

	for _, tt := range tests {
		p := fetchProblem(t, srv, tt.ref)

		assert.Equal(t, tt.status, p.Status, tt.ref)
		assert.Equal(t, tt.code, p.Code, tt.ref)
	}

	assert.Zero(t, h.reads.Load())
}
