package vulncheck_test

import (
	"net/http"
	"testing"

	"github.com/google/go-github/v93/github"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/testing/httpclienttest"

	"go.saifmahmud.name/pkg/tools/release/internal/repository"
	"go.saifmahmud.name/pkg/tools/release/internal/vulncheck"
)

var _ vulncheck.Tracker = vulncheck.GitHub{}

const issues = "GET api.github.com/repos/sikhlana/pkg/issues"

// newGitHub returns a GitHub for sikhlana/pkg sending through a fake that fails the test on any request nobody stubbed.
func newGitHub(t *testing.T) (vulncheck.GitHub, *httpclienttest.Fake) {
	t.Helper()

	fake := httpclienttest.New(t, httpclienttest.WithCodecs(httpnegotiation.JSON{}))

	client, err := github.NewClient(github.WithHTTPClient(&http.Client{Transport: fake.Transport(nil)}))
	require.NoError(t, err)

	g, err := vulncheck.NewGitHub(client, "sikhlana/pkg")
	require.NoError(t, err)

	return g, fake
}

// jsonBody answers with status and a JSON body, as GitHub does.
func jsonBody(status int, body string) httpclienttest.Response {
	return httpclienttest.Body(status, "application/json; charset=utf-8", []byte(body))
}

// decoded returns the JSON body of each request a pattern matched, in the order sent.
func decoded(t *testing.T, fake *httpclienttest.Fake, pattern string) []map[string]any {
	t.Helper()

	records := fake.Matched(pattern)
	bodies := make([]map[string]any, len(records))

	for i, r := range records {
		r.Decode(t, &bodies[i])
	}

	return bodies
}

func TestNewGitHubRejectsInvalidRepository(t *testing.T) {
	// repository.Parse's own tests cover every invalid form.
	_, err := vulncheck.NewGitHub(nil, "sikhlana")
	require.ErrorIs(t, err, repository.ErrInvalid)
}

func TestGitHubFindReadsLaterPages(t *testing.T) {
	g, fake := newGitHub(t)
	fake.Handle(issues, httpclienttest.Func(func(r *http.Request) httpclienttest.Answer {
		if r.URL.Query().Get("page") == "" {
			// A full first page of labelled pull requests, then a link to the next.
			return jsonBody(http.StatusOK, `[{"number": 3, "pull_request": {"url": "x"}}]`).
				WithHeader("Link", `<https://api.github.com/repos/sikhlana/pkg/issues?page=2>; rel="next"`)
		}

		return jsonBody(http.StatusOK, `[{"number": 5, "body": "the issue"}]`)
	}))

	issue, ok, err := g.Find(t.Context(), vulncheck.Label)
	require.NoError(t, err)

	assert.True(t, ok)
	assert.Equal(t, vulncheck.Issue{Number: 5, Body: "the issue"}, issue)

	var pages []string

	for _, r := range fake.Matched(issues) {
		pages = append(pages, r.URL.Query().Get("page"))
	}

	assert.Equal(t, []string{"", "2"}, pages)
}

func TestGitHubFindSkipsPullRequests(t *testing.T) {
	g, fake := newGitHub(t)
	fake.Handle(issues, jsonBody(http.StatusOK, `[
		{"number": 3, "body": "a pull request", "pull_request": {"url": "x"}},
		{"number": 5, "body": "the issue"},
		{"number": 9, "body": "a newer issue"}
	]`))

	issue, ok, err := g.Find(t.Context(), "govulncheck")
	require.NoError(t, err)

	assert.True(t, ok)
	assert.Equal(t, vulncheck.Issue{Number: 5, Body: "the issue"}, issue)

	records := fake.Matched(issues)
	require.Len(t, records, 1)
	assert.Equal(t, "direction=asc&labels=govulncheck&per_page=100&sort=created&state=open", records[0].URL.RawQuery)
}

func TestGitHubFindNone(t *testing.T) {
	g, fake := newGitHub(t)
	fake.Handle(issues, jsonBody(http.StatusOK, `[]`))

	_, ok, err := g.Find(t.Context(), "govulncheck")
	require.NoError(t, err)

	assert.False(t, ok)
}

func TestGitHubFindError(t *testing.T) {
	g, fake := newGitHub(t)
	fake.Handle(issues, jsonBody(http.StatusInternalServerError, `{"message":"Server Error"}`))

	_, _, err := g.Find(t.Context(), "govulncheck")
	require.ErrorContains(t, err, "listing issues labelled govulncheck")
}

func TestGitHubEnsureLabel(t *testing.T) {
	const create = "POST api.github.com/repos/sikhlana/pkg/labels"

	g, fake := newGitHub(t)
	fake.Handle("GET api.github.com/repos/sikhlana/pkg/labels/govulncheck",
		jsonBody(http.StatusOK, `{"name":"govulncheck"}`))
	fake.Handle("GET api.github.com/repos/sikhlana/pkg/labels/missing",
		jsonBody(http.StatusNotFound, `{"message":"Not Found"}`))
	fake.Handle("GET api.github.com/repos/sikhlana/pkg/labels/broken",
		jsonBody(http.StatusInternalServerError, `{"message":"Server Error"}`))
	fake.Handle(create, jsonBody(http.StatusCreated, `{}`))

	require.NoError(t, g.EnsureLabel(t.Context(), "govulncheck"))
	assert.Empty(t, fake.Matched(create))

	require.NoError(t, g.EnsureLabel(t.Context(), "missing"))
	assert.Equal(t, []map[string]any{{
		"name":        "missing",
		"color":       "b60205",
		"description": "Vulnerabilities found by the weekly govulncheck scan",
	}}, decoded(t, fake, create))

	require.ErrorContains(t, g.EnsureLabel(t.Context(), "broken"), "looking up label broken")
}

func TestGitHubCreate(t *testing.T) {
	const create = "POST api.github.com/repos/sikhlana/pkg/issues"

	g, fake := newGitHub(t)
	fake.Handle(create, jsonBody(http.StatusCreated, `{"number": 12}`))

	number, err := g.Create(t.Context(), "Title", "Body", "govulncheck")
	require.NoError(t, err)

	assert.Equal(t, 12, number)
	assert.Equal(t, []map[string]any{{"title": "Title", "body": "Body", "labels": []any{"govulncheck"}}},
		decoded(t, fake, create))
}

func TestGitHubEditCommentAndClose(t *testing.T) {
	const (
		update  = "PATCH api.github.com/repos/sikhlana/pkg/issues/12"
		comment = "POST api.github.com/repos/sikhlana/pkg/issues/12/comments"
	)

	g, fake := newGitHub(t)
	fake.Handle(update, jsonBody(http.StatusOK, `{}`))
	fake.Handle(comment, jsonBody(http.StatusCreated, `{}`))

	require.NoError(t, g.Edit(t.Context(), 12, "New body"))
	require.NoError(t, g.Comment(t.Context(), 12, "A comment"))
	require.NoError(t, g.Close(t.Context(), 12))

	assert.Equal(t, []map[string]any{
		{"body": "New body"},
		{"state": "closed", "state_reason": "completed"},
	}, decoded(t, fake, update))
	assert.Equal(t, []map[string]any{{"body": "A comment"}}, decoded(t, fake, comment))
}

func TestGitHubErrors(t *testing.T) {
	g, fake := newGitHub(t)
	fake.Handle("api.github.com/", jsonBody(http.StatusUnprocessableEntity, `{"message":"Validation Failed"}`))

	_, err := g.Create(t.Context(), "Title", "Body", "govulncheck")
	require.ErrorContains(t, err, "creating issue")
	require.ErrorContains(t, g.Edit(t.Context(), 12, "Body"), "editing issue #12")
	require.ErrorContains(t, g.Comment(t.Context(), 12, "Body"), "commenting on issue #12")
	require.ErrorContains(t, g.Close(t.Context(), 12), "closing issue #12")
}
