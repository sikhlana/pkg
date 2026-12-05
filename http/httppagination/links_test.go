package httppagination_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httppagination"
)

// mustURL parses raw, failing the test on an error.
func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()

	u, err := url.Parse(raw)
	require.NoError(t, err)

	return u
}

// nextLink writes the headers of a 30-row paginator for page 1 of 15, requested at raw, and returns its next link.
func nextLink(t *testing.T, raw string) string {
	t.Helper()

	h := http.Header{}

	httppagination.NewPaginator(seq(1, 15), 30, httppagination.Page{Number: 1, Size: 15}).
		WriteHeaders(h, mustURL(t, raw))

	return linksOf(t, h)["next"]
}

func TestLinksKeepTheQueryString(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "no query", raw: "/users", want: "?page=2"},
		{name: "page only", raw: "/users?page=1", want: "?page=2"},
		{
			name: "page in the middle",
			raw:  "/users?search=tay+lor&page=1&sort=name",
			want: "?search=tay+lor&sort=name&page=2",
		},
		{
			name: "unsorted, repeated keys",
			raw:  "/posts?q=digest&category=digest&sort=newest&q=more",
			want: "?q=digest&q=more&category=digest&sort=newest&page=2",
		},
		{name: "empty value", raw: "/users?status=&page=1", want: "?status=&page=2"},
		{name: "escaped key", raw: "/users?a%26b=c%3Dd", want: "?a%26b=c%3Dd&page=2"},
		{name: "malformed pair", raw: "/users?bad=%zz&ok=1", want: "?ok=1&page=2"},
		{name: "repeated page", raw: "/users?page=1&page=7", want: "?page=2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, nextLink(t, tt.raw))
		})
	}
}

func TestLinksFiltersSurvive(t *testing.T) {
	h := http.Header{}
	u := mustURL(t, "/orders?status=open&sort=created&page=2&per_page=10")

	httppagination.NewPaginator(seq(11, 20), 45, httppagination.Page{Number: 2, Size: 10}).WriteHeaders(h, u)

	links := linksOf(t, h)

	assert.Equal(t, "?status=open&sort=created&per_page=10&page=3", links["next"])
	assert.Equal(t, "?status=open&sort=created&per_page=10&page=1", links["first"])
}

func TestLinksBehindAPrefix(t *testing.T) {
	h := http.Header{}

	// The service sees /orders?page=2; the client asked for /api/orders?page=2.
	httppagination.NewPaginator(seq(21, 40), 45, httppagination.Page{Number: 2, Size: 20}).
		WriteHeaders(h, mustURL(t, "/orders?page=2"))

	next := mustURL(t, linksOf(t, h)["next"])

	assert.Equal(
		t,
		"/api/orders?page=3",
		mustURL(t, "https://example.com/api/orders?page=2").ResolveReference(next).RequestURI(),
	)
}
