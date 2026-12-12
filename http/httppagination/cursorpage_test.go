package httppagination_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/crypt"
	"go.saifmahmud.name/pkg/http/httppagination"
)

// fetch reads a page of ids from store, sorted ascending, as a keyset query would: the first rows, the rows after
// the page's key, or the rows before it in descending order, up to the page's fetch size.
func fetch(store []int, page httppagination.CursorPage[orderKey]) []int {
	k, ok := page.Key()

	var rows []int

	switch {
	case !ok:
		rows = slices.Clone(store)
	case page.Backward():
		for _, id := range slices.Backward(store) {
			if id < k.ID {
				rows = append(rows, id)
			}
		}
	default:
		for _, id := range store {
			if id > k.ID {
				rows = append(rows, id)
			}
		}
	}

	return rows[:min(len(rows), page.FetchSize())]
}

// cursorClient pages through a store of ids with a page size of 3, as a client following cursors would.
type cursorClient struct {
	t       *testing.T
	keyring *crypt.Keyring
	store   []int
}

// pageAt requests the listing with cursor, empty for the first page, and returns the paginator.
func (c cursorClient) pageAt(cursor string) *httppagination.CursorPaginator[int] {
	c.t.Helper()

	r := httptest.NewRequestWithContext(
		c.t.Context(),
		http.MethodGet,
		"/orders?status=open&cursor="+url.QueryEscape(cursor),
		nil,
	)

	page, err := httppagination.CursorQuery{Cursor: cursor}.Resolve[orderKey](r, c.keyring, 3, 100)
	require.NoError(c.t, err)

	p, err := httppagination.NewCursorPaginator(c.t.Context(), fetch(c.store, page), page, at)
	require.NoError(c.t, err)

	return p
}

// next returns p's next cursor, failing the test when it has none.
func next(t *testing.T, p *httppagination.CursorPaginator[int]) string {
	t.Helper()

	cursor, ok := p.NextCursor()
	require.True(t, ok, "no next cursor")

	return cursor
}

// prev returns p's previous cursor, failing the test when it has none.
func prev(t *testing.T, p *httppagination.CursorPaginator[int]) string {
	t.Helper()

	cursor, ok := p.PrevCursor()
	require.True(t, ok, "no previous cursor")

	return cursor
}

// newClient returns a client over the ids from 1 to 10.
func newClient(t *testing.T) cursorClient {
	t.Helper()

	return cursorClient{t: t, keyring: newKeyring(t, key("a")), store: seq(1, 10)}
}

func TestCursorFirstPage(t *testing.T) {
	first := newClient(t).pageAt("")

	assert.Equal(t, []int{1, 2, 3}, first.Items())
	assert.Equal(t, 3, first.PerPage())
	next(t, first)

	_, ok := first.PrevCursor()
	assert.False(t, ok)
}

func TestCursorFollowingNext(t *testing.T) {
	c := newClient(t)
	second := c.pageAt(next(t, c.pageAt("")))

	assert.Equal(t, []int{4, 5, 6}, second.Items())
	next(t, second)
	prev(t, second)
}

func TestCursorLastPage(t *testing.T) {
	c := newClient(t)
	p := c.pageAt("")

	for range 3 {
		p = c.pageAt(next(t, p))
	}

	assert.Equal(t, []int{10}, p.Items())
	prev(t, p)

	_, ok := p.NextCursor()
	assert.False(t, ok)
}

func TestCursorBackAndForth(t *testing.T) {
	c := newClient(t)
	first := c.pageAt("")
	second := c.pageAt(next(t, first))
	third := c.pageAt(next(t, second))

	backToSecond := c.pageAt(prev(t, third))

	assert.Equal(t, second.Items(), backToSecond.Items())
	assert.Equal(t, []int{7, 8, 9}, c.pageAt(next(t, backToSecond)).Items())
}

func TestCursorBackToTheStart(t *testing.T) {
	c := newClient(t)
	first := c.pageAt("")
	p := c.pageAt(next(t, c.pageAt(next(t, first))))

	for {
		cursor, ok := p.PrevCursor()

		if !ok {
			break
		}

		p = c.pageAt(cursor)
	}

	assert.Equal(t, first.Items(), p.Items())
	assert.Equal(t, []int{4, 5, 6}, c.pageAt(next(t, p)).Items())
}

func TestCursorRowsPastTheCursorDeleted(t *testing.T) {
	c := newClient(t)
	cursor := next(t, c.pageAt(""))

	c.store = seq(1, 3)

	empty := c.pageAt(cursor)

	assert.NotNil(t, empty.Items())
	assert.Empty(t, empty.Items())

	_, ok := empty.NextCursor()
	assert.False(t, ok)

	// The way back starts one row past the incoming cursor's row, 3.
	back := c.pageAt(prev(t, empty))

	assert.Equal(t, []int{1, 2}, back.Items())
}

func TestCursorRowsBeforeTheCursorDeleted(t *testing.T) {
	c := newClient(t)
	cursor := prev(t, c.pageAt(next(t, c.pageAt(""))))

	c.store = seq(4, 10)

	empty := c.pageAt(cursor)

	assert.Empty(t, empty.Items())

	_, ok := empty.PrevCursor()
	assert.False(t, ok)

	// The way forward starts one row past the incoming cursor's row, 4.
	assert.Equal(t, []int{5, 6, 7}, c.pageAt(next(t, empty)).Items())
}

func TestCursorPaginatorMap(t *testing.T) {
	c := newClient(t)
	second := c.pageAt(next(t, c.pageAt("")))

	mapped := second.Map(at)

	assert.Equal(t, []orderKey{at(4), at(5), at(6)}, mapped.Items())
	mappedNext, _ := mapped.NextCursor()
	mappedPrev, _ := mapped.PrevCursor()

	assert.Equal(t, next(t, second), mappedNext)
	assert.Equal(t, prev(t, second), mappedPrev)
}
