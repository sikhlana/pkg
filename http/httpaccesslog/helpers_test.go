package httpaccesslog_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"go.saifmahmud.name/pkg/http/httpaccesslog"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/requestinfo"
)

// secret stands for a value that must never be logged.
const secret = "8F3A1C"

// record is one record a recorder kept: its attributes, those of the logger it came through included, as strings, with
// one in a group keyed group.name; the trace its context carried, "" for none; and the whole of it as JSON.
type record struct {
	Level   slog.Level
	Message string
	Attrs   map[string]string
	TraceID string
	JSON    string
}

// recorder is a slog.Handler that keeps every record at level or above.
type recorder struct {
	level   slog.Level
	mu      *sync.Mutex
	records *[]record
	attrs   []slog.Attr
}

func newRecorder(level slog.Level) *recorder {
	return &recorder{level: level, mu: &sync.Mutex{}, records: &[]record{}}
}

func (r *recorder) Enabled(_ context.Context, level slog.Level) bool {
	return level >= r.level
}

func (r *recorder) Handle(ctx context.Context, rec slog.Record) error {
	rec = rec.Clone()
	rec.AddAttrs(r.attrs...)

	var encoded bytes.Buffer

	if err := slog.NewJSONHandler(&encoded, &slog.HandlerOptions{Level: slog.LevelDebug}).Handle(ctx, rec); err != nil {
		return err
	}

	attrs := make(map[string]string)

	rec.Attrs(func(a slog.Attr) bool {
		flatten(attrs, "", a)

		return true
	})

	var traceID string

	if sc := trace.SpanContextFromContext(ctx); sc.HasTraceID() {
		traceID = sc.TraceID().String()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	*r.records = append(*r.records, record{
		Level: rec.Level, Message: rec.Message, Attrs: attrs, TraceID: traceID, JSON: encoded.String(),
	})

	return nil
}

func (r *recorder) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &recorder{level: r.level, mu: r.mu, records: r.records, attrs: slices.Concat(r.attrs, attrs)}
}

func (r *recorder) WithGroup(string) slog.Handler {
	return r
}

// all returns every record kept so far.
func (r *recorder) all() []record {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(*r.records)
}

// flatten adds a to attrs under its key after prefix, a group's attributes each under the group's key and a dot.
func flatten(attrs map[string]string, prefix string, a slog.Attr) {
	if a.Value.Kind() != slog.KindGroup {
		attrs[prefix+a.Key] = a.Value.String()

		return
	}

	for _, member := range a.Value.Group() {
		flatten(attrs, prefix+a.Key+".", member)
	}
}

// site is a real server named public with the access log on it.
type site struct {
	// spec is the access log's.
	spec httpaccesslog.Spec
	// level is the app's log level, Info when unset.
	level slog.Level
	// handler is what the server serves, inside middleware and the access log.
	handler    http.HandlerFunc
	middleware []httpserver.Middleware
	// config and params are httpserver's.
	config httpserver.Config
	params httpserver.ProviderParams
	// http2 makes send's client speak HTTP/2, without TLS.
	http2 bool
}

// run serves s, calls send with a client and the server's URL, then stops the server and returns what was logged. The
// server drains first, so every request send made has been logged.
func (s site) run(t *testing.T, send func(client *http.Client, url string)) []record {
	t.Helper()

	rec := newRecorder(s.level)
	s.serve(t, rec, send)

	return rec.all()
}

// serve is run logging to rec.
func (s site) serve(t *testing.T, rec *recorder, send func(client *http.Client, url string)) {
	t.Helper()

	m, err := httpaccesslog.NewProvider(httpaccesslog.ProviderParams{Logger: slog.New(rec)})(
		s.spec,
		httpaccesslog.WithName("public"),
	)
	require.NoError(t, err)

	s.config.Host = "127.0.0.1"
	s.config.ShutdownTimeout = 5 * time.Second

	server, err := httpserver.NewProvider(s.params)(httpserver.Spec{
		Config:           s.config,
		UnencryptedHTTP2: true,
		Handler:          httpserver.Chain(s.handler, append([]httpserver.Middleware{m}, s.middleware...)...),
	})
	require.NoError(t, err)
	require.NoError(t, server.Listen(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- server.Serve(ctx) }()

	protocols := new(http.Protocols)
	protocols.SetHTTP1(!s.http2)
	protocols.SetUnencryptedHTTP2(s.http2)

	client := &http.Client{Transport: &http.Transport{Protocols: protocols}}

	defer func() {
		client.CloseIdleConnections()
		cancel()
		assert.NoError(t, <-done)
	}()

	send(client, "http://"+server.Addr().String())
}

// get returns a send that requests path and returns nothing: the caller checks what was logged.
func get(t *testing.T, path string) func(client *http.Client, url string) {
	return func(client *http.Client, url string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url+path, nil)
		require.NoError(t, err)

		// An aborted request fails here, as it should.
		if res, doErr := client.Do(req); doErr == nil {
			require.NoError(t, res.Body.Close())
		}
	}
}

// only returns the one record in records, failing the test when there's any other number.
func only(t *testing.T, records []record) record {
	t.Helper()

	require.Len(t, records, 1)
	assert.Equal(t, "http request", records[0].Message)

	return records[0]
}

// answer is a handler that answers status.
func answer(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }
}

// answerNamed is a handler that answers the status the request's path names, such as /404.
func answerNamed(statuses map[string]int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(statuses[strings.TrimPrefix(r.URL.Path, "/")])
	}
}

// reportRoute reports the route template with values, as a router does, then calls next.
func reportRoute(template string, values []requestinfo.Value, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if info, ok := requestinfo.FromContext(r.Context()); ok {
			info.SetRoute(requestinfo.Route{Template: template, Values: values})
		}

		next(w, r)
	}
}

// reportRPC reports rpc, as an RPC server does, then calls next.
func reportRPC(rpc requestinfo.RPC, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if info, ok := requestinfo.FromContext(r.Context()); ok {
			info.SetRPC(rpc)
		}

		next(w, r)
	}
}
