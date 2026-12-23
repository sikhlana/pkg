package githubclient_test

import (
	"net/http"
	"testing"

	"github.com/google/go-github/v93/github"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/testing/httpclienttest"

	"go.saifmahmud.name/pkg/tools/release/internal/githubclient"
)

func TestClientSendsTheToken(t *testing.T) {
	fake := httpclienttest.New(t)
	fake.Handle("GET api.github.com/repos/sikhlana/pkg",
		httpclienttest.Body(http.StatusOK, "application/json", []byte(`{"full_name":"sikhlana/pkg"}`)))

	var client *github.Client

	app := fxtest.New(t,
		httpclient.Module,
		httpnegotiation.Module,
		githubclient.Module,
		fx.Supply(githubclient.Config{Token: "t0ken", Repository: "sikhlana/pkg"}),
		fake.Option(),
		fx.Populate(&client),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	repo, _, err := client.Repositories.Get(t.Context(), "sikhlana", "pkg")
	require.NoError(t, err)
	assert.Equal(t, "sikhlana/pkg", repo.GetFullName())

	records := fake.Matched("GET api.github.com/repos/sikhlana/pkg")
	require.Len(t, records, 1)
	assert.Equal(t, "Bearer t0ken", records[0].Header.Get("Authorization"))
}
