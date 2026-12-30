package httpaccesslog_test

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"go.saifmahmud.name/pkg/http/httpaccesslog"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
	"go.saifmahmud.name/pkg/http/httpserver/requestinfo"
)

var (
	_ httpserver.Middleware        = (*httpaccesslog.Middleware)(nil)
	_ httpserver.OrderedMiddleware = (*httpaccesslog.Middleware)(nil)
)

func TestALineIsLoggedForAHandledRequest(t *testing.T) {
	t.Parallel()

	s := site{
		handler: func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "pong") },
		config:  httpserver.Config{TrustedProxies: clientip.TrustedProxies{Loopback: true}},
	}

	got := only(t, s.run(t, func(client *http.Client, url string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url+"/ping", nil)
		require.NoError(t, err)

		req.Header.Set("User-Agent", "probe/1.0")
		req.Header.Set("X-Forwarded-For", "203.0.113.7")

		res, err := client.Do(req)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
	}))

	duration, err := time.ParseDuration(got.Attrs["duration"])
	require.NoError(t, err)
	assert.Positive(t, duration)

	delete(got.Attrs, "duration")

	assert.Equal(t, slog.LevelInfo, got.Level)
	assert.Equal(t, map[string]string{
		"server":        "public",
		"method":        "GET",
		"status":        "200",
		"response_size": "4",
		"client_ip":     "203.0.113.7",
		"user_agent":    "probe/1.0",
	}, got.Attrs)
}

func TestNoUserAgentIsLoggedWhenNoneWasSent(t *testing.T) {
	t.Parallel()

	got := only(t, site{handler: answer(http.StatusOK)}.run(t, func(client *http.Client, url string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		require.NoError(t, err)

		// net/http sends its own unless the header is set to nothing.
		req.Header.Set("User-Agent", "")

		res, err := client.Do(req)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
	}))

	assert.NotContains(t, got.Attrs, "user_agent")
}

func TestARequestRefusedByOtherMiddlewareIsLogged(t *testing.T) {
	t.Parallel()

	auth := httpserver.MiddlewareFunc(func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		w.WriteHeader(http.StatusUnauthorized)
	})

	s := site{
		handler:    reportRoute("/users", nil, answer(http.StatusOK)),
		middleware: []httpserver.Middleware{auth},
	}

	got := only(t, s.run(t, get(t, "/users")))
	assert.Equal(t, "401", got.Attrs["status"])
	assert.NotContains(t, got.Attrs, "route")
}

func TestARecoveredPanicIsLoggedAsWhatTheClientGot(t *testing.T) {
	t.Parallel()

	recovery := httpserver.Ordered(-1000, httpserver.MiddlewareFunc(
		func(w http.ResponseWriter, r *http.Request, next http.Handler) {
			defer func() {
				if recover() != nil {
					w.WriteHeader(http.StatusInternalServerError)
				}
			}()

			next.ServeHTTP(w, r)
		},
	))

	s := site{
		handler:    func(http.ResponseWriter, *http.Request) { panic("the handler broke") },
		middleware: []httpserver.Middleware{recovery},
	}

	got := only(t, s.run(t, get(t, "/")))
	assert.Equal(t, "500", got.Attrs["status"])
	assert.NotContains(t, got.Attrs, "aborted")
}

func TestAStreamIsLoggedOnceItEnds(t *testing.T) {
	t.Parallel()

	const length = 100 * time.Millisecond

	rec := newRecorder(slog.LevelInfo)
	release := make(chan struct{})

	s := site{handler: func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "data: 1\n\n")
		_ = http.NewResponseController(w).Flush()

		<-release
		time.Sleep(length)
	}}

	s.serve(t, rec, func(client *http.Client, url string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		require.NoError(t, err)

		res, err := client.Do(req)
		require.NoError(t, err)

		event := make([]byte, len("data: 1\n\n"))
		_, err = io.ReadFull(res.Body, event)
		require.NoError(t, err)

		assert.Empty(t, rec.all(), "the stream is still open")
		close(release)

		_, err = io.Copy(io.Discard, res.Body)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
	})

	duration, err := time.ParseDuration(only(t, rec.all()).Attrs["duration"])
	require.NoError(t, err)
	assert.GreaterOrEqual(t, duration, length)
}

// tracing returns httpserver params that record spans, and the recorder that keeps them.
func tracing(t *testing.T) (httpserver.ProviderParams, *tracetest.SpanRecorder) {
	t.Helper()

	spans := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))

	t.Cleanup(func() { _ = provider.Shutdown(t.Context()) })

	return httpserver.ProviderParams{TracerProvider: provider}, spans
}

// Unlike the record's attributes, its context is what a log middleware takes the trace's ids from.
func TestTheRecordsContextCarriesTheRequestsTrace(t *testing.T) {
	t.Parallel()

	params, spans := tracing(t)
	got := only(t, site{handler: answer(http.StatusOK), params: params}.run(t, get(t, "/")))

	require.Len(t, spans.Ended(), 1)
	assert.Equal(t, spans.Ended()[0].SpanContext().TraceID().String(), got.TraceID)
}

func TestMinStatusKeepsTheStatusesFromIt(t *testing.T) {
	t.Parallel()

	statuses := map[string]int{"200": 200, "404": 404, "503": 503}
	send := func(client *http.Client, url string) {
		for _, path := range []string{"/200", "/404", "/503"} {
			get(t, path)(client, url)
		}
	}

	tests := map[int][]string{0: {"200", "404", "503"}, 404: {"404", "503"}, 500: {"503"}, 599: nil}

	for minStatus, want := range tests {
		s := site{handler: answerNamed(statuses)}
		s.spec.Config.MinStatus = minStatus

		var got []string

		for _, r := range s.run(t, send) {
			got = append(got, r.Attrs["status"])
		}

		assert.Equal(t, want, got, "min_status %d", minStatus)
	}
}

func TestEveryLineHasTheOperatorsLevel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		level slog.Level
		app   slog.Level
		want  []slog.Level
	}{
		{"unset", 0, slog.LevelInfo, []slog.Level{slog.LevelInfo, slog.LevelInfo}},
		{"hidden in production", slog.LevelDebug, slog.LevelInfo, nil},
		{"brought back for one run", slog.LevelDebug, slog.LevelDebug, []slog.Level{slog.LevelDebug, slog.LevelDebug}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var served int

			s := site{level: tt.app, handler: func(w http.ResponseWriter, _ *http.Request) {
				served++

				w.WriteHeader(map[int]int{1: http.StatusOK, 2: http.StatusInternalServerError}[served])
			}}
			s.spec.Config.Level = tt.level

			var got []slog.Level

			for _, r := range s.run(t, func(client *http.Client, url string) {
				get(t, "/")(client, url)
				get(t, "/")(client, url)
			}) {
				got = append(got, r.Level)
			}

			assert.Equal(t, tt.want, got)
			assert.Equal(t, 2, served)
		})
	}
}

func TestAHiddenRequestIsPassedStraightThrough(t *testing.T) {
	t.Parallel()

	var recorded bool

	s := site{handler: func(_ http.ResponseWriter, r *http.Request) {
		_, recorded = requestinfo.FromContext(r.Context())
	}}
	s.spec.Config.Level = slog.LevelDebug

	assert.Empty(t, s.run(t, get(t, "/")))
	assert.False(t, recorded)
}

func TestTheRouteIsLoggedNeverThePath(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.Handle("GET /reset/{token}", answer(http.StatusOK))

	tests := []struct {
		name    string
		handler http.HandlerFunc
		path    string
		status  string
		route   map[string]string
	}{
		{
			"a matched route",
			reportRoute("/reset/:token", []requestinfo.Value{{Name: "token", Value: secret}}, answer(http.StatusOK)),
			"/reset/" + secret,
			"200",
			map[string]string{"route": "/reset/:token", "params.token": "***"},
		},
		{"no route", answer(http.StatusNotFound), "/reste/" + secret, "404", map[string]string{}},
		{"a router that reports nothing", mux.ServeHTTP, "/reset/" + secret, "200", map[string]string{}},
		{
			"a route without path values",
			reportRoute("/users", []requestinfo.Value{}, answer(http.StatusOK)),
			"/users",
			"200",
			map[string]string{"route": "/users"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := only(t, site{handler: tt.handler}.run(t, get(t, tt.path)))

			assert.Equal(t, tt.status, got.Attrs["status"])
			assert.NotContains(t, got.JSON, secret)

			route := make(map[string]string)

			for key, value := range got.Attrs {
				if key == "route" || strings.HasPrefix(key, "params") {
					route[key] = value
				}
			}

			assert.Equal(t, tt.route, route)
			assert.Equal(t, len(tt.route) > 1, strings.Contains(got.JSON, `"params"`), "no empty group")
		})
	}
}

func TestValuesAreMaskedUnlessTheirNameIsListed(t *testing.T) {
	t.Parallel()

	user := reportRoute("/users/:id", []requestinfo.Value{{Name: "id", Value: "42"}}, answer(http.StatusOK))
	files := reportRoute("/files/*", []requestinfo.Value{{Name: "*", Value: "reports/8F3A1C"}}, answer(http.StatusOK))

	tests := []struct {
		name    string
		show    []string
		handler http.HandlerFunc
		path    string
		params  map[string]string
		query   string
	}{
		{"nothing listed", nil, user, "/users/42?page=2", map[string]string{"params.id": "***"}, "page=***"},
		{
			"listed names",
			[]string{"id", "page"},
			user,
			"/users/42?page=2&email=a@b.c",
			map[string]string{"params.id": "42"},
			"page=2&email=***",
		},
		{"another case", []string{"ID"}, user, "/users/42", map[string]string{"params.id": "***"}, ""},
		{"a mounted handler's path", nil, files, "/files/reports/8F3A1C", map[string]string{"params.*": "***"}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := site{handler: tt.handler}
			s.spec.Settings.Show = tt.show

			got := only(t, s.run(t, get(t, tt.path)))

			for key, value := range tt.params {
				assert.Equal(t, value, got.Attrs[key])
			}

			if tt.query == "" {
				assert.NotContains(t, got.Attrs, "query")
			} else {
				assert.Equal(t, tt.query, got.Attrs["query"])
			}
		})
	}
}

// A middleware can rewrite the URL and the headers in place, which a copy of the request shares.
func TestTheLineHoldsWhatTheClientSent(t *testing.T) {
	t.Parallel()

	s := site{
		handler: func(w http.ResponseWriter, r *http.Request) {
			r.Method = http.MethodDelete
			r.RemoteAddr = "198.51.100.9:1"
			r.URL.RawQuery = "rewritten=1"
			r.Header.Set("User-Agent", "rewritten")
			r.Header.Set("X-Forwarded-For", "6.6.6.6")
			w.WriteHeader(http.StatusOK)
		},
		config: httpserver.Config{TrustedProxies: clientip.TrustedProxies{Loopback: true}},
	}

	got := only(t, s.run(t, func(client *http.Client, url string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url+"/?page=2", nil)
		require.NoError(t, err)

		req.Header.Set("User-Agent", "probe/1.0")
		req.Header.Set("X-Forwarded-For", "203.0.113.7")

		res, err := client.Do(req)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
	}))

	assert.Equal(t, "GET", got.Attrs["method"])
	assert.Equal(t, "203.0.113.7", got.Attrs["client_ip"])
	assert.Equal(t, "page=***", got.Attrs["query"])
	assert.Equal(t, "probe/1.0", got.Attrs["user_agent"])
}

// Under -race, it fails if the line reads anything a handler that outlived its timeout can still write.
func TestAHandlerStillRunningCanChangeItsRequest(t *testing.T) {
	t.Parallel()

	rec := newRecorder(slog.LevelInfo)
	returned := make(chan struct{})

	timeout := httpserver.MiddlewareFunc(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		http.TimeoutHandler(next, 10*time.Millisecond, "").ServeHTTP(w, r)
	})

	s := site{
		handler: func(_ http.ResponseWriter, r *http.Request) {
			defer close(returned)

			<-r.Context().Done()

			for ended := time.Now(); len(rec.all()) == 0 && time.Since(ended) < 5*time.Second; {
				r.URL.RawQuery = "rewritten=1"
				r.Header.Set("User-Agent", "rewritten")
				r.Header.Set("X-Forwarded-For", "6.6.6.6")
			}
		},
		middleware: []httpserver.Middleware{timeout},
		config:     httpserver.Config{TrustedProxies: clientip.TrustedProxies{Loopback: true}},
	}

	s.serve(t, rec, get(t, "/"))
	<-returned

	assert.Equal(t, "503", only(t, rec.all()).Attrs["status"])
}

func TestAnRPCIsLoggedByItsCode(t *testing.T) {
	t.Parallel()

	const procedure = "acme.v1.SitesService/Get"

	tests := []struct {
		name      string
		rpc       requestinfo.RPC
		minStatus int
		want      map[string]string
	}{
		{
			"a failure sent as a 200",
			requestinfo.RPC{Procedure: procedure, Code: "INTERNAL", Status: http.StatusInternalServerError},
			500,
			map[string]string{"procedure": procedure, "code": "INTERNAL", "status": "500"},
		},
		{
			"a client's fault",
			requestinfo.RPC{Procedure: procedure, Code: "NOT_FOUND", Status: http.StatusNotFound},
			500,
			nil,
		},
		{
			"a success",
			requestinfo.RPC{Procedure: procedure, Code: "OK", Status: http.StatusOK},
			0,
			map[string]string{"procedure": procedure, "code": "OK", "status": "200"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := site{handler: reportRPC(tt.rpc, answer(http.StatusOK))}
			s.spec.Config.MinStatus = tt.minStatus

			records := s.run(t, get(t, "/"+procedure))

			if tt.want == nil {
				assert.Empty(t, records)

				return
			}

			got := only(t, records)

			for key, value := range tt.want {
				assert.Equal(t, value, got.Attrs[key])
			}
		})
	}
}

func TestACallRefusedBeforeTheInterceptorsIsLoggedAsItsResponse(t *testing.T) {
	t.Parallel()

	s := site{handler: func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(http.TrailerPrefix+"Grpc-Status", "4")
		w.WriteHeader(http.StatusOK)
	}}

	got := only(t, s.run(t, get(t, "/acme.v1.SitesService/Get")))

	assert.Equal(t, "200", got.Attrs["status"])
	assert.NotContains(t, got.Attrs, "procedure")
	assert.NotContains(t, got.Attrs, "code")
}

func TestAnAbortedRPCIsLoggedWithNoCode(t *testing.T) {
	t.Parallel()

	s := site{handler: reportRPC(requestinfo.RPC{Procedure: "acme.v1.SitesService/Get"},
		func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
	)}

	got := only(t, s.run(t, get(t, "/")))

	assert.Equal(t, "acme.v1.SitesService/Get", got.Attrs["procedure"])
	assert.Equal(t, "true", got.Attrs["aborted"])
	assert.NotContains(t, got.Attrs, "code")
	assert.NotContains(t, got.Attrs, "status")
}

func TestALineHoldsNothingElseFromTheRequest(t *testing.T) {
	t.Parallel()

	errSecret := errors.New("secret-error")

	s := site{handler: func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)

		w.Header().Set("Set-Cookie", "session=secret-set-cookie")
		http.Error(w, errSecret.Error(), http.StatusInternalServerError)
	}}
	s.spec.Settings.Show = []string{"page"}

	got := only(t, s.run(t, func(client *http.Client, url string) {
		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			url+"/secret-path?page=2&token=secret-query&secret-bare",
			strings.NewReader(`{"password":"secret-body"}`),
		)
		require.NoError(t, err)

		req.Header.Set("Authorization", "Bearer secret-authorization")
		req.Header.Set("Cookie", "session=secret-cookie")
		req.Header.Set("Referer", "https://example.com/secret-referer")
		req.Header.Set("X-Api-Key", "secret-header")
		req.SetBasicAuth("secret-user", "secret-password")

		res, err := client.Do(req)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
	}))

	assert.Equal(t, "500", got.Attrs["status"])
	assert.Equal(t, "page=2&token=***&***", got.Attrs["query"])
	assert.NotContains(t, got.JSON, "secret")
}

func TestAHandlerCanExtendItsDeadlineAndFlush(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})

	s := site{handler: func(w http.ResponseWriter, _ *http.Request) {
		rc := http.NewResponseController(w)

		assert.NoError(t, rc.SetWriteDeadline(time.Now().Add(time.Minute)))
		assert.NoError(t, rc.SetReadDeadline(time.Now().Add(time.Minute)))

		_, _ = io.WriteString(w, "part")

		assert.NoError(t, rc.Flush())

		<-release
	}}

	only(t, s.run(t, func(client *http.Client, url string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		require.NoError(t, err)

		res, err := client.Do(req)
		require.NoError(t, err)

		part := make([]byte, 4)
		_, err = io.ReadFull(res.Body, part)
		require.NoError(t, err)
		assert.Equal(t, "part", string(part), "sent while the handler still runs")

		close(release)
		require.NoError(t, res.Body.Close())
	}))
}

func TestAHijackedConnectionIsLoggedWhenItsHandlerReturns(t *testing.T) {
	t.Parallel()

	const upgrade = "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: test\r\n\r\n"

	tests := []struct {
		name string
		// handshake answers the upgrade before or after the handler takes the connection.
		handshake func(t *testing.T, w http.ResponseWriter)
		status    string
	}{
		{"the response writes the handshake", func(t *testing.T, w http.ResponseWriter) {
			w.Header().Set("Connection", "Upgrade")
			w.Header().Set("Upgrade", "test")
			w.WriteHeader(http.StatusSwitchingProtocols)

			conn, _, err := http.NewResponseController(w).Hijack()

			if assert.NoError(t, err) {
				assert.NoError(t, conn.Close())
			}
		}, "101"},
		{"the library writes the handshake", func(t *testing.T, w http.ResponseWriter) {
			conn, _, err := http.NewResponseController(w).Hijack()

			if assert.NoError(t, err) {
				_, err = io.WriteString(conn, upgrade)
				assert.NoError(t, err)
				assert.NoError(t, conn.Close())
			}
		}, "200"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := newRecorder(slog.LevelInfo)
			s := site{handler: func(w http.ResponseWriter, _ *http.Request) { tt.handshake(t, w) }}

			s.serve(t, rec, func(client *http.Client, url string) {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
				require.NoError(t, err)

				req.Header.Set("Connection", "Upgrade")
				req.Header.Set("Upgrade", "test")

				res, err := client.Do(req)
				require.NoError(t, err)
				assert.Equal(t, http.StatusSwitchingProtocols, res.StatusCode)
				require.NoError(t, res.Body.Close())

				// A server doesn't wait for hijacked connections when it stops.
				require.Eventually(t, func() bool { return len(rec.all()) > 0 }, 5*time.Second, time.Millisecond)
			})

			assert.Equal(t, tt.status, only(t, rec.all()).Attrs["status"])
		})
	}
}

func TestAnUploadsTemporaryFilesAreRemoved(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)

	var spilled int

	s := site{handler: func(w http.ResponseWriter, r *http.Request) {
		assert.NoError(t, r.ParseMultipartForm(1))

		entries, err := os.ReadDir(dir)
		assert.NoError(t, err)

		spilled = len(entries)

		w.WriteHeader(http.StatusNoContent)
	}}

	only(t, s.run(t, func(client *http.Client, url string) {
		var body bytes.Buffer

		form := multipart.NewWriter(&body)

		file, err := form.CreateFormFile("upload", "large")
		require.NoError(t, err)

		// ParseMultipartForm keeps 10 MB beyond what it's told to in memory.
		_, err = file.Write(make([]byte, 11<<20))
		require.NoError(t, err)
		require.NoError(t, form.Close())

		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, &body)
		require.NoError(t, err)

		req.Header.Set("Content-Type", form.FormDataContentType())

		res, err := client.Do(req)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
	}))

	assert.Equal(t, 1, spilled)

	left, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestTheSpanKeepsItsNameAndAttributes(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.Handle("GET /users/{id}", answer(http.StatusOK))

	params, spans := tracing(t)

	only(t, site{handler: mux.ServeHTTP, params: params}.run(t, get(t, "/users/42")))

	// Hidden behind a level the app doesn't log at, so the request passes straight through.
	hidden := site{handler: mux.ServeHTTP, params: params}
	hidden.spec.Config.Level = slog.LevelDebug

	assert.Empty(t, hidden.run(t, get(t, "/users/42")))

	require.Len(t, spans.Ended(), 2)

	logged, without := spans.Ended()[0], spans.Ended()[1]

	assert.Equal(t, "GET /users/{id}", logged.Name())
	assert.Equal(t, without.Name(), logged.Name())
	assert.Equal(t, keys(without), keys(logged))
}

// keys returns the keys of span's attributes, in order.
func keys(span sdktrace.ReadOnlySpan) []string {
	names := make([]string, 0, len(span.Attributes()))

	for _, a := range span.Attributes() {
		names = append(names, string(a.Key))
	}

	return names
}

func TestAnOuterMiddlewaresInfoStillGetsTheReport(t *testing.T) {
	t.Parallel()

	route := requestinfo.Route{Template: "/users/:id", Values: []requestinfo.Value{{Name: "id", Value: "42"}}}
	rpc := requestinfo.RPC{Procedure: "acme.v1.SitesService/Get", Code: "OK", Status: http.StatusOK}

	var info requestinfo.Info

	outer := httpserver.Ordered(-3000, httpserver.MiddlewareFunc(
		func(w http.ResponseWriter, r *http.Request, next http.Handler) {
			next.ServeHTTP(w, r.WithContext(requestinfo.NewContext(r.Context(), &info)))
		},
	))

	s := site{
		handler:    reportRPC(rpc, reportRoute(route.Template, route.Values, answer(http.StatusOK))),
		middleware: []httpserver.Middleware{outer},
	}

	got := only(t, s.run(t, get(t, "/users/42")))

	gotRoute, _ := info.Route()
	assert.Equal(t, route, gotRoute)

	gotRPC, _ := info.RPC()
	assert.Equal(t, rpc, gotRPC)

	assert.Equal(t, "/users/:id", got.Attrs["route"])
	assert.Equal(t, "acme.v1.SitesService/Get", got.Attrs["procedure"])
}

// discarding is a response, and a log's writer, that keeps nothing, so a benchmark measures the middleware alone.
type discarding struct {
	header http.Header
}

func (d discarding) Header() http.Header { return d.header }

func (discarding) WriteHeader(int) {}

func (discarding) Write(b []byte) (int, error) { return len(b), nil }

func (discarding) Flush() {}

func BenchmarkMiddleware(b *testing.B) {
	// It reports a route with a copy of its path values, as httprouter does, then lists names, as route.Show does.
	handler := func(names ...string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if info, ok := requestinfo.FromContext(r.Context()); ok {
				info.SetRoute(requestinfo.Route{
					Template: "/users/:id/posts/:post",
					Values:   []requestinfo.Value{{Name: "id", Value: "42"}, {Name: "post", Value: "7"}},
				})
			}

			if len(names) > 0 {
				httpaccesslog.Show(r.Context(), names...)
			}

			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("pong"))
		})
	}

	// Not io.Discard: golangci-lint's fix turns that into slog.DiscardHandler, which handles no level, and then every
	// request passes straight through.
	logger := slog.New(slog.NewJSONHandler(discarding{}, nil))
	require.True(b, logger.Enabled(b.Context(), slog.LevelInfo))

	logging := func(minStatus int, names ...string) http.Handler {
		m, err := httpaccesslog.NewProvider(httpaccesslog.ProviderParams{Logger: logger})(httpaccesslog.Spec{
			Config: httpaccesslog.Config{MinStatus: minStatus},
			Show:   []string{"page"},
		}, httpaccesslog.WithName("public"))
		require.NoError(b, err)

		return httpserver.Chain(handler(names...), m)
	}

	for _, bb := range []struct {
		name    string
		handler http.Handler
	}{
		{"bare handler", handler()},
		{"below min_status", logging(http.StatusInternalServerError)},
		{"below min_status, with names of its own", logging(http.StatusInternalServerError, "id")},
		{"logged", logging(0)},
		{"logged, with names of its own", logging(0, "id")},
	} {
		b.Run(bb.name, func(b *testing.B) {
			r := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/users/42/posts/7?page=2&token=abc", nil)
			r.Header.Set("User-Agent", "probe/1.0")

			w := discarding{header: make(http.Header)}

			b.ReportAllocs()

			for b.Loop() {
				bb.handler.ServeHTTP(w, r)
			}
		})
	}
}
