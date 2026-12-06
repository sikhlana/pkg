package httppagination_test

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httppagination"
)

// seq returns the integers from first to last.
func seq(first, last int) []int {
	s := []int{}

	for i := first; i <= last; i++ {
		s = append(s, i)
	}

	return s
}

func TestPaginatorMiddlePage(t *testing.T) {
	p := httppagination.NewPaginator(seq(21, 40), 45, httppagination.Page{Number: 2, Size: 20})

	assert.Equal(t, seq(21, 40), p.Items())
	assert.Equal(t, 2, p.CurrentPage())
	assert.Equal(t, 20, p.PerPage())
	assert.Equal(t, 45, p.Total())
	assert.Equal(t, 3, p.LastPage())

	prev, ok := p.PrevPage()
	require.True(t, ok)
	assert.Equal(t, 1, prev)

	next, ok := p.NextPage()
	require.True(t, ok)
	assert.Equal(t, 3, next)
}

func TestPaginatorOnlyPage(t *testing.T) {
	p := httppagination.NewPaginator(seq(1, 5), 5, httppagination.Page{Number: 1, Size: 20})

	assert.Equal(t, 1, p.LastPage())

	_, ok := p.PrevPage()
	assert.False(t, ok)

	_, ok = p.NextPage()
	assert.False(t, ok)
}

func TestPaginatorNoRows(t *testing.T) {
	var none []int

	p := httppagination.NewPaginator(none, 0, httppagination.Page{Number: 1, Size: 20})

	assert.NotNil(t, p.Items())
	assert.Empty(t, p.Items())
	assert.Equal(t, 0, p.Total())
	assert.Equal(t, 1, p.LastPage())
}

func TestPaginatorPastTheLast(t *testing.T) {
	var none []int

	p := httppagination.NewPaginator(none, 45, httppagination.Page{Number: 9, Size: 20})

	assert.Empty(t, p.Items())
	assert.Equal(t, 45, p.Total())
	assert.Equal(t, 3, p.LastPage())

	prev, ok := p.PrevPage()
	require.True(t, ok)
	assert.Equal(t, 3, prev)

	_, ok = p.NextPage()
	assert.False(t, ok)
}

func TestPaginatorMap(t *testing.T) {
	p := httppagination.NewPaginator([]int{1, 2}, 5, httppagination.Page{Number: 2, Size: 2})

	mapped := p.Map(func(id int) string { return "post " + strconv.Itoa(id) })

	assert.Equal(t, []string{"post 1", "post 2"}, mapped.Items())
	assert.Equal(t, 2, mapped.CurrentPage())
	assert.Equal(t, 3, mapped.LastPage())
	assert.Equal(t, 5, mapped.Total())
}

func TestSimplePaginatorExtraRow(t *testing.T) {
	p := httppagination.NewSimplePaginator(seq(1, 21), httppagination.Page{Number: 1, Size: 20})

	assert.Equal(t, seq(1, 20), p.Items())

	next, ok := p.NextPage()
	require.True(t, ok)
	assert.Equal(t, 2, next)

	_, ok = p.PrevPage()
	assert.False(t, ok)
}

func TestSimplePaginatorNoExtraRow(t *testing.T) {
	p := httppagination.NewSimplePaginator(seq(1, 12), httppagination.Page{Number: 1, Size: 20})

	assert.Equal(t, seq(1, 12), p.Items())

	_, ok := p.NextPage()
	assert.False(t, ok)
}

func TestSimplePaginatorMiddlePage(t *testing.T) {
	p := httppagination.NewSimplePaginator([]int{4, 5, 6}, httppagination.Page{Number: 2, Size: 2})

	assert.Equal(t, []int{4, 5}, p.Items())

	prev, ok := p.PrevPage()
	require.True(t, ok)
	assert.Equal(t, 1, prev)

	next, ok := p.NextPage()
	require.True(t, ok)
	assert.Equal(t, 3, next)
}

func TestSimplePaginatorPastTheEnd(t *testing.T) {
	var none []int

	p := httppagination.NewSimplePaginator(none, httppagination.Page{Number: 9, Size: 20})

	assert.NotNil(t, p.Items())
	assert.Empty(t, p.Items())

	prev, ok := p.PrevPage()
	require.True(t, ok)
	assert.Equal(t, 8, prev)

	_, ok = p.NextPage()
	assert.False(t, ok)
}

func TestSimplePaginatorMap(t *testing.T) {
	p := httppagination.NewSimplePaginator([]int{1, 2, 3}, httppagination.Page{Number: 2, Size: 2})

	mapped := p.Map(strconv.Itoa)

	assert.Equal(t, []string{"1", "2"}, mapped.Items())

	next, ok := mapped.NextPage()
	require.True(t, ok)
	assert.Equal(t, 3, next)
}
