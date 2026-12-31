package httpaccesslog_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpaccesslog"
	"go.saifmahmud.name/pkg/http/httpserver"
)

func TestProviderChecksTheSpec(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		spec httpaccesslog.Spec
		key  string
	}{
		{"a status that isn't one", httpaccesslog.Spec{Config: httpaccesslog.Config{MinStatus: 5}}, "min_status"},
		{
			"a level that isn't one of the four",
			httpaccesslog.Spec{Config: httpaccesslog.Config{Level: slog.LevelInfo + 2}},
			"level",
		},
		{
			"an empty name",
			httpaccesslog.Spec{Show: []string{"id", ""}},
			"Settings.Show[1]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m, err := httpaccesslog.NewProvider(httpaccesslog.ProviderParams{})(tt.spec)

			assert.Nil(t, m)
			assertKey(t, tt.key, err)
		})
	}
}

// standalone sends one request to handler inside m through net/http's test server.
func standalone(t *testing.T, m httpserver.Middleware, handler http.Handler) {
	t.Helper()

	server := httptest.NewServer(httpserver.Chain(handler, m))
	defer server.Close()

	get(t, "/ping")(server.Client(), server.URL)
}

func TestStandaloneLogsNoServer(t *testing.T) {
	t.Parallel()

	rec := newRecorder(slog.LevelInfo)

	m, err := httpaccesslog.NewProvider(httpaccesslog.ProviderParams{Logger: slog.New(rec)})(
		httpaccesslog.Spec{},
		nil,
	)
	require.NoError(t, err)

	standalone(t, m, answer(http.StatusNoContent))

	got := only(t, rec.all())
	assert.Equal(t, "204", got.Attrs["status"])
	assert.Equal(t, "127.0.0.1", got.Attrs["client_ip"])
	assert.NotContains(t, got.Attrs, "server")
}

func TestWithoutALoggerItServesAndLogsNothing(t *testing.T) {
	t.Parallel()

	m, err := httpaccesslog.NewProvider(httpaccesslog.ProviderParams{})(httpaccesslog.Spec{})
	require.NoError(t, err)

	served := false

	standalone(t, m, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true }))
	assert.True(t, served)
}
