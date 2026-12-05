package httppagination_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/http/httppagination"
)

func TestPaginatorHeaders(t *testing.T) {
	var none []int

	tests := []struct {
		name      string
		paginator *httppagination.Paginator[int]
		target    string
		want      http.Header
	}{
		{
			name:      "middle page",
			paginator: httppagination.NewPaginator(seq(21, 40), 45, httppagination.Page{Number: 2, Size: 20}),
			target:    "/orders?per_page=20&page=2",
			want: http.Header{
				"Pagination-Page":        {"2"},
				"Pagination-Per-Page":    {"20"},
				"Pagination-Total":       {"45"},
				"Pagination-Total-Pages": {"3"},
				"Pagination-Prev-Page":   {"1"},
				"Pagination-Next-Page":   {"3"},
				"Link": {
					`<?per_page=20&page=1>; rel="first", <?per_page=20&page=1>; rel="prev", ` +
						`<?per_page=20&page=3>; rel="next", <?per_page=20&page=3>; rel="last"`,
				},
			},
		},
		{
			name:      "only page",
			paginator: httppagination.NewPaginator(seq(1, 5), 5, httppagination.Page{Number: 1, Size: 20}),
			target:    "/orders",
			want: http.Header{
				"Pagination-Page":        {"1"},
				"Pagination-Per-Page":    {"20"},
				"Pagination-Total":       {"5"},
				"Pagination-Total-Pages": {"1"},
				"Link":                   {`<?page=1>; rel="first", <?page=1>; rel="last"`},
			},
		},
		{
			name:      "no rows",
			paginator: httppagination.NewPaginator(none, 0, httppagination.Page{Number: 1, Size: 20}),
			target:    "/orders",
			want: http.Header{
				"Pagination-Page":        {"1"},
				"Pagination-Per-Page":    {"20"},
				"Pagination-Total":       {"0"},
				"Pagination-Total-Pages": {"1"},
				"Link":                   {`<?page=1>; rel="first", <?page=1>; rel="last"`},
			},
		},
		{
			name:      "page 9 of 3",
			paginator: httppagination.NewPaginator(none, 45, httppagination.Page{Number: 9, Size: 20}),
			target:    "/orders?page=9",
			want: http.Header{
				"Pagination-Page":        {"9"},
				"Pagination-Per-Page":    {"20"},
				"Pagination-Total":       {"45"},
				"Pagination-Total-Pages": {"3"},
				"Pagination-Prev-Page":   {"3"},
				"Link":                   {`<?page=1>; rel="first", <?page=3>; rel="prev", <?page=3>; rel="last"`},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}

			tt.paginator.WriteHeaders(h, mustURL(t, tt.target))

			assert.Equal(t, tt.want, h)
		})
	}
}

func TestSimplePaginatorHeaders(t *testing.T) {
	var none []int

	tests := []struct {
		name      string
		paginator *httppagination.SimplePaginator[int]
		target    string
		want      http.Header
	}{
		{
			name:      "extra row present",
			paginator: httppagination.NewSimplePaginator(seq(1, 21), httppagination.Page{Number: 1, Size: 20}),
			target:    "/orders",
			want: http.Header{
				"Pagination-Page":      {"1"},
				"Pagination-Per-Page":  {"20"},
				"Pagination-Next-Page": {"2"},
				"Link":                 {`<?page=1>; rel="first", <?page=2>; rel="next"`},
			},
		},
		{
			name:      "no extra row",
			paginator: httppagination.NewSimplePaginator(seq(1, 12), httppagination.Page{Number: 1, Size: 20}),
			target:    "/orders",
			want: http.Header{
				"Pagination-Page":     {"1"},
				"Pagination-Per-Page": {"20"},
				"Link":                {`<?page=1>; rel="first"`},
			},
		},
		{
			name:      "past the end",
			paginator: httppagination.NewSimplePaginator(none, httppagination.Page{Number: 9, Size: 20}),
			target:    "/orders?page=9",
			want: http.Header{
				"Pagination-Page":      {"9"},
				"Pagination-Per-Page":  {"20"},
				"Pagination-Prev-Page": {"8"},
				"Link":                 {`<?page=1>; rel="first", <?page=8>; rel="prev"`},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}

			tt.paginator.WriteHeaders(h, mustURL(t, tt.target))

			assert.Equal(t, tt.want, h)
		})
	}
}

func TestCursorPaginatorHeaders(t *testing.T) {
	c := newClient(t)
	first := c.pageAt("")
	middle := c.pageAt(next(t, first))
	last := c.pageAt(next(t, c.pageAt(next(t, c.pageAt(next(t, first))))))

	tests := []struct {
		name      string
		paginator *httppagination.CursorPaginator[int]
		want      func(next, prev string) http.Header
	}{
		{
			name:      "first page",
			paginator: first,
			want: func(next, _ string) http.Header {
				return http.Header{
					"Pagination-Per-Page":    {"3"},
					"Pagination-Next-Cursor": {next},
					"Link":                   {`<?status=open&cursor=` + next + `>; rel="next"`},
				}
			},
		},
		{
			name:      "middle page",
			paginator: middle,
			want: func(next, prev string) http.Header {
				return http.Header{
					"Pagination-Per-Page":    {"3"},
					"Pagination-Next-Cursor": {next},
					"Pagination-Prev-Cursor": {prev},
					"Link": {
						`<?status=open&cursor=` + prev + `>; rel="prev", <?status=open&cursor=` + next + `>; rel="next"`,
					},
				}
			},
		},
		{
			name:      "last page",
			paginator: last,
			want: func(_, prev string) http.Header {
				return http.Header{
					"Pagination-Per-Page":    {"3"},
					"Pagination-Prev-Cursor": {prev},
					"Link":                   {`<?status=open&cursor=` + prev + `>; rel="prev"`},
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}

			tt.paginator.WriteHeaders(h, mustURL(t, "/orders?cursor=abc&status=open"))

			next, _ := tt.paginator.NextCursor()
			prev, _ := tt.paginator.PrevCursor()

			assert.Equal(t, tt.want(next, prev), h)
		})
	}
}

func TestWriteHeadersKeepsExistingLinks(t *testing.T) {
	deprecation := `<https://docs.example.com/v2>; rel="deprecation"`
	u := mustURL(t, "/orders")
	c := newClient(t)

	tests := []struct {
		name  string
		write func(http.Header)
		want  string
	}{
		{
			name: "offset",
			write: func(h http.Header) {
				httppagination.NewPaginator(seq(1, 5), 5, httppagination.Page{Number: 1, Size: 20}).WriteHeaders(h, u)
			},
			want: `<?page=1>; rel="first", <?page=1>; rel="last"`,
		},
		{
			name: "simple",
			write: func(h http.Header) {
				httppagination.NewSimplePaginator(seq(1, 5), httppagination.Page{Number: 1, Size: 20}).
					WriteHeaders(h, u)
			},
			want: `<?page=1>; rel="first"`,
		},
		{
			name: "cursor",
			write: func(h http.Header) {
				c.pageAt("").WriteHeaders(h, u)
			},
			want: `<?cursor=` + next(t, c.pageAt("")) + `>; rel="next"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}

			h.Set("Link", deprecation)
			tt.write(h)

			assert.Equal(t, []string{deprecation, tt.want}, h.Values("Link"))
		})
	}
}
