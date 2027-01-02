package cmd_test

import (
	"bytes"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/log"
	"go.saifmahmud.name/pkg/testing/httpclienttest"

	"go.saifmahmud.name/pkg/cmd/release/internal/app"
	"go.saifmahmud.name/pkg/cmd/release/internal/cmd"
	"go.saifmahmud.name/pkg/cmd/release/internal/fixture"
	"go.saifmahmud.name/pkg/cmd/release/internal/publish"
)

// sharedConfig is one .release.yaml holding every section publish and vulncheck read, as an operator would write it
// for both.
const sharedConfig = "github:\n  token: t0ken\n  repository: sikhlana/pkg\nproxy:\n  base_url: https://proxy.test\n"

// runWired builds the app a command runs from runners, with every HTTP client sending through fake, starts it under
// fxtest and runs its one runner. Settings come from the environment or the working directory's config file, never
// the user's own.
func runWired(t *testing.T, fake *httpclienttest.Fake, runners fx.Option) error {
	t.Helper()

	t.Setenv("HOME", t.TempDir())

	var registered []kernelrun.Runner

	fxApp := fxtest.New(t,
		log.Module,
		log.WithDestination(io.Discard),
		app.Modules(),
		runners,
		fake.Option(),
		fx.Invoke(fx.Annotate(func(r []kernelrun.Runner) { registered = r }, fx.ParamTags(kernelrun.RunnerGroup))),
	)
	fxApp.RequireStart()
	t.Cleanup(fxApp.RequireStop)

	require.Len(t, registered, 1)

	return registered[0].Func(t.Context())
}

// publishFixture returns a throwaway repository, the working directory for the rest of the test, holding logger at
// 0.1.0 with no release, and its HEAD.
func publishFixture(t *testing.T) (fixture.Repo, string) {
	t.Helper()

	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	sha := f.Commit("Add logger (#1)")
	t.Chdir(f.Root)

	return f, sha
}

// GitHub's endpoints publish reaches for the wiring tests' repository.
const (
	findRelease    = "GET api.github.com/repos/sikhlana/pkg/releases/tags/logger/v0.1.0"
	createRelease  = "POST api.github.com/repos/sikhlana/pkg/releases"
	findRepository = "GET api.github.com/repos/sikhlana/pkg"
)

// newPublishFake returns a fake GitHub for a repository of the given visibility, where logger has no release yet. It
// fails the test on any other request, to a module proxy included.
func newPublishFake(t *testing.T, visibility string) *httpclienttest.Fake {
	t.Helper()

	fake := httpclienttest.New(t)
	fake.Handle(
		findRelease,
		httpclienttest.Body(http.StatusNotFound, "application/json", []byte(`{"message":"Not Found"}`)),
	)
	fake.Handle(createRelease, httpclienttest.Body(http.StatusCreated, "application/json", []byte(`{}`)))
	fake.Handle(findRepository, httpclienttest.Body(http.StatusOK, "application/json",
		[]byte(`{"visibility":"`+visibility+`"}`)))

	return fake
}

// requirePublished runs publish's runner the way CI does, through the settings, the HTTP clients, go-github and the
// adapters, and checks that logger's release reaches GitHub with the token, and its version the proxy at proxyHost.
func requirePublished(t *testing.T, sha, proxyHost string) {
	t.Helper()

	announce := "GET " + proxyHost + "/github.com/release-fixture/pkg/logger/@v/v0.1.0.info"

	fake := newPublishFake(t, "public")
	fake.Handle(announce, httpclienttest.Status(http.StatusOK))

	var out bytes.Buffer

	err := runWired(t, fake, cmd.PublishRunners(publish.Request{Jobs: 1, Out: &out, Getenv: noEnv}))
	require.NoError(t, err)
	assert.Contains(t, out.String(), "| logger | logger/v0.1.0 | created |")

	require.Len(t, fake.Matched(findRelease), 1)

	created := fake.Matched(createRelease)
	require.Len(t, created, 1)
	assert.Equal(t, "Bearer t0ken", created[0].Header.Get("Authorization"))

	var body map[string]any

	created[0].Decode(t, &body)
	assert.Equal(t, map[string]any{
		"tag_name":         "logger/v0.1.0",
		"name":             "logger/v0.1.0",
		"target_commitish": sha,
		"body":             "- Add logger (#1)\n",
		"make_latest":      "false",
	}, body)

	assert.Len(t, fake.Matched(findRepository), 1)
	assert.Len(t, fake.Matched(announce), 1)
}

// TestPublishWiring runs publish with its settings in the environment, as the release workflow sets them, so the token
// and repository reach GitHub before publish ever runs on main.
func TestPublishWiring(t *testing.T) {
	_, sha := publishFixture(t)

	t.Setenv("RELEASE_GITHUB_TOKEN", "t0ken")
	t.Setenv("RELEASE_GITHUB_REPOSITORY", "sikhlana/pkg")

	requirePublished(t, sha, "proxy.golang.org")
}

// TestPublishReadsTheSharedConfigFile runs publish with its settings in the config file vulncheck reads too.
func TestPublishReadsTheSharedConfigFile(t *testing.T) {
	f, sha := publishFixture(t)
	f.Write(".release.yaml", sharedConfig)

	requirePublished(t, sha, "proxy.test")
}

// TestPublishInAPrivateRepository runs publish as the release workflow of a private repository does: the release is
// created, and nothing but GitHub hears of it.
func TestPublishInAPrivateRepository(t *testing.T) {
	publishFixture(t)
	t.Setenv("RELEASE_GITHUB_TOKEN", "t0ken")
	t.Setenv("RELEASE_GITHUB_REPOSITORY", "sikhlana/pkg")

	fake := newPublishFake(t, "private")

	var out bytes.Buffer

	err := runWired(t, fake, cmd.PublishRunners(publish.Request{Jobs: 1, Out: &out, Getenv: noEnv}))
	require.NoError(t, err)

	assert.Contains(t, out.String(), "| logger | logger/v0.1.0 | created |")
	assert.Contains(t, out.String(), "the repository isn't public")
	assert.NotContains(t, out.String(), "warning: ")
	assert.Len(t, fake.Matched(createRelease), 1)

	for _, r := range fake.Requests() {
		assert.Equal(t, "api.github.com", r.URL.Host)
	}
}
