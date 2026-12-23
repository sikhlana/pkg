package cmd_test

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/testing/httpclienttest"

	"go.saifmahmud.name/pkg/tools/release/cmd"
	"go.saifmahmud.name/pkg/tools/release/internal/fixture"
	"go.saifmahmud.name/pkg/tools/release/internal/vulncheck"
)

// vulncheckFixture returns a throwaway repository, the working directory for the rest of the test, holding logger, and
// a stand-in for govulncheck that finds GO-2026-4441 in every module it scans.
func vulncheckFixture(t *testing.T) (fixture.Repo, string) {
	t.Helper()

	recorded, err := filepath.Abs(filepath.Join("..", "internal", "vulncheck", "testdata", "govulncheck.json"))
	require.NoError(t, err)

	govulncheck := filepath.Join(t.TempDir(), "govulncheck")
	require.NoError(t, os.WriteFile(govulncheck, []byte("#!/bin/sh\ncat '"+recorded+"'\n"), 0o700))

	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Commit("Add logger (#1)")
	t.Chdir(f.Root)

	return f, govulncheck
}

// requireIssueOpened runs vulncheck's runner the way the weekly workflow does, through the settings, the HTTP clients,
// go-github and the tracker, over a scan with findings, and checks that the issue it opens reaches GitHub with the
// token.
func requireIssueOpened(t *testing.T, govulncheck string) {
	t.Helper()

	const (
		find   = "GET api.github.com/repos/sikhlana/pkg/issues"
		label  = "GET api.github.com/repos/sikhlana/pkg/labels/govulncheck"
		create = "POST api.github.com/repos/sikhlana/pkg/issues"
	)

	fake := httpclienttest.New(t)
	fake.Handle(find, httpclienttest.Body(http.StatusOK, "application/json", []byte(`[]`)))
	fake.Handle(label, httpclienttest.Body(http.StatusOK, "application/json", []byte(`{"name":"govulncheck"}`)))
	fake.Handle(create, httpclienttest.Body(http.StatusCreated, "application/json", []byte(`{"number":12}`)))

	var out bytes.Buffer

	err := runWired(t, fake, cmd.VulncheckRunners(vulncheck.Request{
		Govulncheck: govulncheck,
		Jobs:        1,
		Out:         &out,
		Getenv:      noEnv,
	}))
	require.NoError(t, err)
	assert.Contains(t, out.String(), "issue: opened #12\n")

	created := fake.Matched(create)
	require.Len(t, created, 1)
	assert.Equal(t, "Bearer t0ken", created[0].Header.Get("Authorization"))

	var body struct {
		Title  string   `json:"title"`
		Body   string   `json:"body"`
		Labels []string `json:"labels"`
	}

	created[0].Decode(t, &body)
	assert.Equal(t, vulncheck.Title, body.Title)
	assert.Equal(t, []string{vulncheck.Label}, body.Labels)
	assert.Contains(t, body.Body, "GO-2026-4441")
}

// TestVulncheckWiring runs vulncheck with its settings in the environment, as the weekly workflow sets them, so the
// token and repository reach the issue before the workflow ever runs.
func TestVulncheckWiring(t *testing.T) {
	_, govulncheck := vulncheckFixture(t)

	t.Setenv("RELEASE_GITHUB_TOKEN", "t0ken")
	t.Setenv("RELEASE_GITHUB_REPOSITORY", "sikhlana/pkg")

	requireIssueOpened(t, govulncheck)
}

// TestVulncheckReadsTheSharedConfigFile runs vulncheck with its settings in the config file publish reads too, whose
// proxy section vulncheck never uses.
func TestVulncheckReadsTheSharedConfigFile(t *testing.T) {
	f, govulncheck := vulncheckFixture(t)
	f.Write(".release.yaml", sharedConfig)

	requireIssueOpened(t, govulncheck)
}
