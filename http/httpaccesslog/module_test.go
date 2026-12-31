package httpaccesslog_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httpaccesslog"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// servers is what a test injects to reach the servers an app provides.
type servers struct {
	fx.In

	Public  *httpserver.Server `name:"httpserver:server:public"`
	Private *httpserver.Server `name:"httpserver:server:private"`
}

// provided provides a server named name whose handler answers 204, adding name to built once it's built.
func provided(name string, built *[]string) fx.Option {
	return httpserver.ProvideServer(name, func() httpserver.Spec {
		*built = append(*built, name)

		return httpserver.Spec{
			Config:  httpserver.Config{Host: "127.0.0.1", ShutdownTimeout: 5 * time.Second},
			Handler: answer(http.StatusNoContent),
		}
	})
}

// specOf returns a constructor returning spec.
func specOf(spec httpaccesslog.Spec) func() httpaccesslog.Spec {
	return func() httpaccesslog.Spec { return spec }
}

// logged starts an app of opts with the public and private servers, sends each one request, and returns the lines rec
// kept once both have stopped.
func logged(t *testing.T, rec *recorder, opts ...fx.Option) []record {
	t.Helper()

	var (
		built []string
		got   servers
	)

	app := fxtest.New(t,
		httpserver.Module, httpaccesslog.Module,
		provided("public", &built), provided("private", &built),
		fx.Options(opts...),
		fx.Invoke(func(s servers) { got = s }),
	)
	app.RequireStart()

	for _, server := range []*httpserver.Server{got.Public, got.Private} {
		require.NoError(t, server.Listen(t.Context()))

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)

		go func() { done <- server.Serve(ctx) }()

		get(t, "/ping?page=2")(http.DefaultClient, "http://"+server.Addr().String())
		cancel()
		require.NoError(t, <-done)
	}

	app.RequireStop()

	// httpserver logs its servers' lifecycle through the same logger.
	return slices.DeleteFunc(rec.all(), func(r record) bool { return r.Message != "http request" })
}

func TestOnlyTheChosenServerIsLogged(t *testing.T) {
	t.Parallel()

	rec := newRecorder(slog.LevelInfo)
	spec := httpaccesslog.Spec{Show: []string{"page"}}

	got := only(t, logged(t, rec,
		fx.Supply(slog.New(rec)),
		httpaccesslog.ProvideMiddleware("public", specOf(spec)),
	))

	assert.Equal(t, "public", got.Attrs["server"])
	assert.Equal(t, "204", got.Attrs["status"])
	assert.Equal(t, "page=2", got.Attrs["query"])
}

func TestEachServerHasItsOwnSpec(t *testing.T) {
	t.Parallel()

	rec := newRecorder(slog.LevelInfo)

	records := logged(t, rec,
		fx.Supply(slog.New(rec)),
		httpaccesslog.ProvideMiddleware("public", specOf(
			httpaccesslog.Spec{Config: httpaccesslog.Config{Level: slog.LevelWarn}},
		)),
		httpaccesslog.ProvideMiddleware("private", specOf(httpaccesslog.Spec{})),
	)

	levels := make(map[string]slog.Level)

	for _, r := range records {
		levels[r.Attrs["server"]] = r.Level
	}

	assert.Equal(t, map[string]slog.Level{"public": slog.LevelWarn, "private": slog.LevelInfo}, levels)
}

func TestAnAppWithNoLoggerLogsNothing(t *testing.T) {
	t.Parallel()

	assert.Empty(t, logged(t, newRecorder(slog.LevelInfo),
		httpaccesslog.ProvideMiddleware("public", specOf(httpaccesslog.Spec{}))))
}

func TestAConstructorTakesAnnotations(t *testing.T) {
	t.Parallel()

	rec := newRecorder(slog.LevelInfo)

	got := only(t, logged(
		t,
		rec,
		fx.Supply(
			slog.New(rec),
			fx.Annotate(httpaccesslog.Config{Level: slog.LevelError}, fx.ResultTags(`name:"public"`)),
		),
		httpaccesslog.ProvideMiddleware("public", func(c httpaccesslog.Config) (httpaccesslog.Spec, error) {
			return httpaccesslog.Spec{Config: c}, nil
		}, fx.ParamTags(`name:"public"`)),
	))

	assert.Equal(t, slog.LevelError, got.Level)
}

func TestStartupFails(t *testing.T) {
	t.Parallel()

	errSecrets := errors.New("no secrets")

	tests := []struct {
		name     string
		wiring   fx.Option
		sentinel error
		text     string
	}{
		{
			"a misspelled server",
			httpaccesslog.ProvideMiddleware("pubilc", specOf(httpaccesslog.Spec{})),
			httpserver.ErrUnknownServer,
			`"pubilc"`,
		},
		{
			"an invalid server name",
			httpaccesslog.ProvideMiddleware("Public API", specOf(httpaccesslog.Spec{})),
			httpaccesslog.ErrInvalidName,
			`"Public API"`,
		},
		{
			"a constructor returning the config",
			httpaccesslog.ProvideMiddleware("public", func() httpaccesslog.Config { return httpaccesslog.Config{} }),
			httpaccesslog.ErrInvalidBuild,
			`"public"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var built []string

			app := fx.New(fx.NopLogger, httpserver.Module, httpaccesslog.Module, provided("public", &built), tt.wiring)

			require.ErrorIs(t, app.Err(), tt.sentinel)
			require.ErrorContains(t, app.Err(), tt.text)
			assert.Equal(t, 1, strings.Count(app.Err().Error(), tt.sentinel.Error()), "reported once: %v", app.Err())
			assert.Empty(t, built, "the server isn't built to find out")
		})
	}

	// These two take building the server, so only a command that does fails.
	for name, tt := range map[string]struct {
		constructor any
		check       func(t *testing.T, err error)
	}{
		"a constructor returning an error": {
			func() (httpaccesslog.Spec, error) { return httpaccesslog.Spec{}, errSecrets },
			func(t *testing.T, err error) { require.ErrorIs(t, err, errSecrets) },
		},
		"an empty name in Show": {
			specOf(httpaccesslog.Spec{Show: []string{""}}),
			func(t *testing.T, err error) {
				require.ErrorContains(t, err, `building access log "public"`)
				require.ErrorContains(t, err, "Settings.Show[0]")
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var built []string

			app := fx.New(fx.NopLogger,
				httpserver.Module, httpaccesslog.Module, provided("public", &built), provided("private", &built),
				httpaccesslog.ProvideMiddleware("public", tt.constructor),
				fx.Invoke(func(servers) {}),
			)
			tt.check(t, app.Err())
		})
	}
}

func TestTheSameServerTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	var built []string

	app := fx.New(fx.NopLogger,
		httpserver.Module, httpaccesslog.Module, provided("public", &built),
		httpaccesslog.ProvideMiddleware("public", specOf(httpaccesslog.Spec{})),
		httpaccesslog.ProvideMiddleware("public", specOf(httpaccesslog.Spec{})),
	)

	require.ErrorContains(t, app.Err(), "httpaccesslog:instance::wired:public")
	assert.Empty(t, built)
}
