package httpopenapi_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpopenapi"
)

func TestConfigServerURLs(t *testing.T) {
	t.Parallel()

	cfg := httpopenapi.Config{ServerURLs: []string{"https://api.example.com", "https://eu.api.example.com"}}

	require.NoError(t, configvalidator.Validate(&cfg))

	doc := load(t, router(t, httpopenapi.Params{Spec: httpopenapi.Spec{Config: cfg}}), httpopenapi.DefaultPath)

	require.Len(t, doc.Servers, 2)
	assert.Equal(t, "https://api.example.com", doc.Servers[0].URL)
	assert.Equal(t, "https://eu.api.example.com", doc.Servers[1].URL)
}

func TestConfigNoServerURLs(t *testing.T) {
	t.Parallel()

	require.NoError(t, configvalidator.Validate(&httpopenapi.Config{}))

	doc := raw(t, router(t, httpopenapi.Params{}))

	assert.NotContains(t, doc, "servers")
}

func TestConfigInvalidServerURL(t *testing.T) {
	t.Parallel()

	err := configvalidator.Validate(&httpopenapi.Config{ServerURLs: []string{"https://api.example.com", "not a url"}})

	assert.ErrorContains(t, err, "server_urls")
}
