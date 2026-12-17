package httphealth_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httphealth"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/kernelrun"
)

// readiness is the readiness body, as a probe parses it.
type readiness struct {
	Status    string            `json:"status"`
	Timestamp time.Time         `json:"timestamp"`
	Failures  map[string]string `json:"failures"`
	System    *struct {
		Version         string `json:"version"`
		GoroutinesCount int    `json:"goroutines_count"`
	} `json:"system"`
	Component struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"component"`
}

// serve requests path from h and returns the status code and body.
func serve(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))

	return rec.Code, rec.Body.String()
}

// ready requests path from h and returns the status code and the parsed readiness body.
func ready(t *testing.T, h http.Handler, path string) (int, readiness) {
	t.Helper()

	status, body := serve(t, h, path)

	var r readiness

	require.NoError(t, json.Unmarshal([]byte(body), &r), body)

	return status, r
}

// fetch requests path from the server at addr and returns the status code and body. It asserts nothing, so
// goroutines other than the test's can call it.
func fetch(ctx context.Context, addr net.Addr, path string) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr.String()+path, nil)
	if err != nil {
		return 0, "", err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)

	return resp.StatusCode, string(body), err
}

// fetchReady requests path from the server at addr and returns the status code and the parsed readiness body.
func fetchReady(t *testing.T, addr net.Addr, path string) (int, readiness) {
	t.Helper()

	status, body, err := fetch(t.Context(), addr, path)
	require.NoError(t, err)

	var r readiness

	require.NoError(t, json.Unmarshal([]byte(body), &r), body)

	return status, r
}

// checker builds a Checker without fx from checks.
func checker(t *testing.T, checks ...httphealth.Check) *httphealth.Checker {
	t.Helper()

	c, err := httphealth.New(httphealth.Params{Checks: checks})
	require.NoError(t, err)

	return c
}

// handler builds a Handler without fx from checks.
func handler(t *testing.T, checks ...httphealth.Check) *httphealth.Handler {
	t.Helper()

	return httphealth.NewHandler(httphealth.HandlerParams{Checker: checker(t, checks...)})
}

// built builds a plaintext httpserver server on 127.0.0.1:0 without fx, with settings, and binds it, closing it at
// the end of the test.
func built(t *testing.T, settings httpserver.Settings) *httpserver.Server {
	t.Helper()

	s, err := httpserver.NewProvider(httpserver.ProviderParams{})(
		httpserver.Spec{Config: plain(), Settings: settings, Handler: answering("api")},
	)
	require.NoError(t, err)
	require.NoError(t, s.Listen(t.Context()))
	t.Cleanup(func() { _ = s.Close() })

	return s
}

// running builds a Checker without fx following the server s, run as name.
func running(t *testing.T, name string, s *httpserver.Server) *httphealth.Checker {
	t.Helper()

	c := checker(t)
	require.NoError(t, c.Follow(httpserver.Running{Name: name, Server: s}))

	return c
}

// serveIn runs s.Serve on ctx in a goroutine and returns a channel that receives its result.
func serveIn(ctx context.Context, s *httpserver.Server) <-chan error {
	done := make(chan error, 1)

	go func() { done <- s.Serve(ctx) }()

	return done
}

// passing is a check that always passes.
func passing(context.Context) error {
	return nil
}

// toggle is a check whose result a test sets, counting its runs.
type toggle struct {
	mu    sync.Mutex
	err   error
	calls int
}

func (c *toggle) check(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.calls++

	return c.err
}

func (c *toggle) set(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.err = err
}

func (c *toggle) runs() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.calls
}

// plain returns an httpserver Config for a plaintext server on 127.0.0.1:0.
func plain() httpserver.Config {
	return httpserver.Config{Host: "127.0.0.1", ShutdownTimeout: time.Second}
}

// healthConfig returns the health server's Config on 127.0.0.1:0.
func healthConfig() httphealth.Config {
	return httphealth.Config{Config: plain()}
}

// answering is a handler that answers with its name.
func answering(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, name)
	})
}

// provide provides the httpserver server name, answering with its name, with a drain delay of delay.
func provide(name string, delay time.Duration) fx.Option {
	return httpserver.ProvideServer(name, func() httpserver.Spec {
		return httpserver.Spec{
			Config:     plain(),
			DrainDelay: delay,
			Handler:    answering(name),
		}
	})
}

// mounted provides the httpserver server name serving the module's Handler under /health, with a drain delay of
// delay.
func mounted(name string, delay time.Duration) fx.Option {
	return httpserver.ProvideServer(name, func(h *httphealth.Handler) httpserver.Spec {
		return httpserver.Spec{
			Config:     plain(),
			DrainDelay: delay,
			Handler:    http.StripPrefix("/health", h),
		}
	})
}

// started holds the servers of an app once it has started; a server the app doesn't build is nil.
type started struct {
	Health   *httpserver.Server
	API      *httpserver.Server
	Internal *httpserver.Server
}

// appServers is what the background runner injects to reach the app's servers.
type appServers struct {
	fx.In

	API      *httpserver.Server `name:"httpserver:server:api"      optional:"true"`
	Internal *httpserver.Server `name:"httpserver:server:internal" optional:"true"`
}

// background runs an app of opts under kernelrun until the returned cancel is called, and returns the app's servers
// once it has started, and a channel receiving the app's result. withHealth says whether the command runs the health
// server, so its server can be injected.
func background(t *testing.T, withHealth bool, opts ...fx.Option) (started, context.CancelFunc, <-chan error) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)

	up := make(chan started, 1)
	result := make(chan error, 1)

	var health *httpserver.Server

	if withHealth {
		opts = append(opts, fx.Invoke(fx.Annotate(
			func(s *httpserver.Server) { health = s },
			fx.ParamTags(httphealth.BuiltServer),
		)))
	}

	opts = append(opts, kernelrun.ProvideRunner("background", func(s appServers) kernelrun.Func {
		return func(ctx context.Context) error {
			up <- started{Health: health, API: s.API, Internal: s.Internal}

			<-ctx.Done()

			return nil
		}
	}))

	go func() { result <- run(ctx, opts...) }()

	select {
	case s := <-up:
		return s, cancel, result
	case err := <-result:
		require.FailNow(t, "the app stopped before starting", "%v", err)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "timed out waiting for the app to start")
	}

	return started{}, cancel, result
}

// run runs an app of opts under kernelrun.
func run(ctx context.Context, opts ...fx.Option) error {
	return kernelrun.Run(ctx, kernelrun.Options{StopTimeout: 10 * time.Second}, opts...)
}

// idle registers a runner that returns at once, for commands that run nothing else.
var idle = kernelrun.WithRunner("idle", func(context.Context) error { return nil })

// discard is a logger that drops every record.
var discard = slog.New(slog.DiscardHandler)

// waitFor returns what done receives, failing the test if nothing arrives within a few seconds.
func waitFor[T any](t *testing.T, done <-chan T) T {
	t.Helper()

	select {
	case v := <-done:
		return v
	case <-time.After(10 * time.Second):
		require.FailNow(t, "timed out waiting")

		var zero T

		return zero
	}
}

// configKeys returns every key t's fields decode from, as configvalidator names them, beneath prefix.
func configKeys(t reflect.Type, prefix string) []string {
	var keys []string

	for f := range t.Fields() {
		segment, ok := configvalidator.KeySegment(f)

		if !ok {
			continue
		}

		key := prefix

		if segment != "" {
			key = strings.TrimPrefix(prefix+"."+segment, ".")
		}

		if f.Type.Kind() == reflect.Struct && !configvalidator.DecodesText(f.Type) {
			keys = append(keys, configKeys(f.Type, key)...)

			continue
		}

		keys = append(keys, key)
	}

	return keys
}
