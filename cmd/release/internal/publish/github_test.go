package publish_test

import (
	"net/http"
	"testing"

	"github.com/google/go-github/v93/github"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/testing/httpclienttest"

	"go.saifmahmud.name/pkg/cmd/release/internal/publish"
	"go.saifmahmud.name/pkg/cmd/release/internal/repository"
)

var _ publish.Releases = publish.GitHub{}

// newGitHub returns a GitHub for sikhlana/pkg sending through a fake that fails the test on any request nobody stubbed.
func newGitHub(t *testing.T) (publish.GitHub, *httpclienttest.Fake) {
	t.Helper()

	fake := httpclienttest.New(t, httpclienttest.WithCodecs(httpnegotiation.JSON{}))

	client, err := github.NewClient(github.WithHTTPClient(&http.Client{Transport: fake.Transport(nil)}))
	require.NoError(t, err)

	g, err := publish.NewGitHub(client, "sikhlana/pkg")
	require.NoError(t, err)

	return g, fake
}

// jsonBody answers with status and a JSON body, as GitHub does.
func jsonBody(status int, body string) httpclienttest.Answer {
	return httpclienttest.Body(status, "application/json; charset=utf-8", []byte(body))
}

func TestNewGitHubRejectsInvalidRepository(t *testing.T) {
	// repository.Parse's own tests cover every invalid form.
	_, err := publish.NewGitHub(nil, "sikhlana")
	require.ErrorIs(t, err, repository.ErrInvalid)
}

func TestGitHubExists(t *testing.T) {
	g, fake := newGitHub(t)
	fake.Handle("GET api.github.com/repos/sikhlana/pkg/releases/tags/logger/v0.3.0",
		jsonBody(http.StatusOK, `{"tag_name":"logger/v0.3.0"}`))
	fake.Handle("GET api.github.com/repos/sikhlana/pkg/releases/tags/logger/v0.4.0",
		jsonBody(http.StatusNotFound, `{"message":"Not Found"}`))
	fake.Handle("GET api.github.com/repos/sikhlana/pkg/releases/tags/logger/v0.5.0",
		jsonBody(http.StatusInternalServerError, `{"message":"Server Error"}`))

	exists, err := g.Exists(t.Context(), "logger/v0.3.0")
	require.NoError(t, err)
	assert.True(t, exists)

	exists, err = g.Exists(t.Context(), "logger/v0.4.0")
	require.NoError(t, err)
	assert.False(t, exists)

	_, err = g.Exists(t.Context(), "logger/v0.5.0")
	require.ErrorContains(t, err, "looking up release logger/v0.5.0")
}

func TestGitHubCreate(t *testing.T) {
	g, fake := newGitHub(t)
	fake.Handle("POST api.github.com/repos/sikhlana/pkg/releases", jsonBody(http.StatusCreated, `{}`))

	require.NoError(
		t,
		g.Create(t.Context(), publish.Release{Tag: "logger/v0.4.0", Target: "abc123", Notes: "- Change\n"}),
	)
	require.NoError(t, g.Create(t.Context(), publish.Release{Tag: "logger/v0.3.0", Notes: "- Old\n"}))

	records := fake.Matched("POST api.github.com/repos/sikhlana/pkg/releases")
	require.Len(t, records, 2)

	bodies := make([]map[string]any, len(records))

	for i, r := range records {
		r.Decode(t, &bodies[i])
	}

	assert.Equal(t, []map[string]any{
		{
			"tag_name":         "logger/v0.4.0",
			"target_commitish": "abc123",
			"name":             "logger/v0.4.0",
			"body":             "- Change\n",
			"make_latest":      "false",
		},
		{
			"tag_name":    "logger/v0.3.0",
			"name":        "logger/v0.3.0",
			"body":        "- Old\n",
			"make_latest": "false",
		},
	}, bodies)
}

func TestGitHubCreateError(t *testing.T) {
	g, fake := newGitHub(t)
	fake.Handle("POST api.github.com/repos/sikhlana/pkg/releases",
		jsonBody(http.StatusUnprocessableEntity, `{"message":"Validation Failed"}`))

	err := g.Create(t.Context(), publish.Release{Tag: "logger/v0.4.0"})
	require.ErrorContains(t, err, "creating release logger/v0.4.0")
}

// Only a repository GitHub calls public is: one whose visibility is missing would pass as not private.
func TestGitHubPublic(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want bool
	}{
		"public":   {body: `{"private":false,"visibility":"public"}`, want: true},
		"private":  {body: `{"private":true,"visibility":"private"}`},
		"internal": {body: `{"private":true,"visibility":"internal"}`},
		"missing":  {body: `{"private":false}`},
		"unknown":  {body: `{"private":false,"visibility":"shared"}`},
	} {
		t.Run(name, func(t *testing.T) {
			g, fake := newGitHub(t)
			fake.Handle("GET api.github.com/repos/sikhlana/pkg", jsonBody(http.StatusOK, tc.body))

			public, err := g.Public(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.want, public)
		})
	}
}

func TestGitHubPublicError(t *testing.T) {
	g, fake := newGitHub(t)
	fake.Handle("GET api.github.com/repos/sikhlana/pkg",
		jsonBody(http.StatusInternalServerError, `{"message":"Server Error"}`))

	public, err := g.Public(t.Context())
	require.ErrorContains(t, err, "looking up sikhlana/pkg's visibility")
	assert.False(t, public)
}
