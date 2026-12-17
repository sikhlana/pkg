package llmclient_test

import (
	"context"
	"encoding/json/jsontext"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/llm/llmclient"
	"go.saifmahmud.name/pkg/llm/llmschema"
)

// fakeModel is a Model whose answers come from its funcs. It records every request it receives, the API key current
// at each, and what its provider was built with.
type fakeModel struct {
	mu       sync.Mutex
	requests []llmclient.Request
	keys     []string

	spec   llmclient.Spec
	params llmclient.ProviderParams

	caps     llmclient.Capabilities
	complete func(ctx context.Context, req llmclient.Request) (llmclient.Response, error)
	stream   func(ctx context.Context, req llmclient.Request, onDelta func(string) error) (llmclient.StreamResult, error)
	embed    func(ctx context.Context, inputs []string) ([][]float32, llmclient.Usage, error)
	wire     func(schema any) (jsontext.Value, error)
}

// provider returns a Provider that builds m, recording what it was built with.
func (m *fakeModel) provider() llmclient.Provider {
	return func(spec llmclient.Spec, p llmclient.ProviderParams) (llmclient.Model, error) {
		m.mu.Lock()
		defer m.mu.Unlock()

		m.spec, m.params = spec, p

		if m.embed != nil {
			return embeddingModel{m}, nil
		}

		return m, nil
	}
}

func (m *fakeModel) note(req llmclient.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.requests = append(m.requests, req)
	m.keys = append(m.keys, m.params.APIKey())
}

// Requests returns the requests received so far.
func (m *fakeModel) Requests() []llmclient.Request {
	m.mu.Lock()
	defer m.mu.Unlock()

	return slices.Clone(m.requests)
}

// Keys returns the API key current at each request.
func (m *fakeModel) Keys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	return slices.Clone(m.keys)
}

func (m *fakeModel) Complete(ctx context.Context, req llmclient.Request) (llmclient.Response, error) {
	m.note(req)

	if m.complete == nil {
		return llmclient.Response{Text: "ok", Stop: llmclient.StopEnd}, nil
	}

	return m.complete(ctx, req)
}

func (m *fakeModel) Stream(
	ctx context.Context,
	req llmclient.Request,
	onDelta func(string) error,
) (llmclient.StreamResult, error) {
	m.note(req)

	return m.stream(ctx, req, onDelta)
}

func (m *fakeModel) Wire(schema any) (jsontext.Value, error) {
	if m.wire != nil {
		return m.wire(schema)
	}

	return llmschema.Wire(llmschema.OpenAI, schema)
}

func (m *fakeModel) Capabilities() llmclient.Capabilities {
	return m.caps
}

// embeddingModel is a fakeModel that embeds.
type embeddingModel struct {
	*fakeModel
}

func (m embeddingModel) Embed(ctx context.Context, inputs []string) ([][]float32, llmclient.Usage, error) {
	m.note(llmclient.Request{Messages: []llmclient.Message{llmclient.UserMessage(strings.Join(inputs, "|"))}})

	return m.embed(ctx, inputs)
}

// answers returns a complete func giving each text in turn, with usage, stopping at end.
func answers(
	usage llmclient.Usage,
	texts ...string,
) func(context.Context, llmclient.Request) (llmclient.Response, error) {
	var (
		mu   sync.Mutex
		next int
	)

	return func(context.Context, llmclient.Request) (llmclient.Response, error) {
		mu.Lock()
		defer mu.Unlock()

		text := texts[min(next, len(texts)-1)]
		next++

		return llmclient.Response{Text: text, Stop: llmclient.StopEnd, Usage: usage}, nil
	}
}

// spyRecorder records every call and the context it came with.
type spyRecorder struct {
	mu    sync.Mutex
	calls []llmclient.Call
	ctxs  []context.Context
}

func (r *spyRecorder) Record(ctx context.Context, c llmclient.Call) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.calls = append(r.calls, c)
	r.ctxs = append(r.ctxs, ctx)
}

// Calls returns the calls recorded so far.
func (r *spyRecorder) Calls() []llmclient.Call {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.calls)
}

// Contexts returns the contexts recorded so far.
func (r *spyRecorder) Contexts() []context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.ctxs)
}

// config returns a Spec for the provider named, with nothing else set.
func config(provider string) llmclient.Spec {
	return llmclient.Spec{Config: llmclient.Config{Provider: provider, Model: "m-1"}}
}

// newClient builds a client over m without fx.
func newClient(t *testing.T, m *fakeModel, spec llmclient.Spec, rec llmclient.Recorder) *llmclient.Client {
	t.Helper()

	c, err := llmclient.New(llmclient.Params{Name: "chat", Spec: spec, Provider: m.provider(), Recorder: rec})
	require.NoError(t, err)

	return c
}

// app returns the options of an app with the core and httpclient Modules and m registered as local.
func app(m *fakeModel, opts ...fx.Option) fx.Option {
	return fx.Options(
		fx.NopLogger,
		httpclient.Module,
		llmclient.Module,
		llmclient.ProvideProvider("local", func() llmclient.Provider { return m.provider() }),
		fx.Options(opts...),
	)
}

// vendors returns the options of an app with the core and httpclient Modules and two fake providers registered, as
// openai and anthropic.
func vendors(opts ...fx.Option) fx.Option {
	return fx.Options(
		fx.NopLogger,
		httpclient.Module,
		llmclient.Module,
		llmclient.ProvideProvider("openai", func() llmclient.Provider { return (&fakeModel{}).provider() }),
		llmclient.ProvideProvider("anthropic", func() llmclient.Provider { return (&fakeModel{}).provider() }),
		fx.Options(opts...),
	)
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

// injected holds the client named chat.
type injected struct {
	fx.In

	Client *llmclient.Client `name:"llmclient:client:chat"`
}

// inject starts an app from opts and returns the client named chat.
func inject(t *testing.T, opts ...fx.Option) *llmclient.Client {
	t.Helper()

	var got injected

	fxtest.New(t, append(opts, fx.Populate(&got))...).RequireStart().RequireStop()

	return got.Client
}

// served is an httpclient middleware that answers every request itself with body, recording each request. A body
// should end with the request's context, as a real transport's does.
type served struct {
	mu       sync.Mutex
	requests []*http.Request
	body     func(r *http.Request) io.ReadCloser
}

func (s *served) RoundTrip(r *http.Request, _ http.RoundTripper) (*http.Response, error) {
	s.mu.Lock()
	s.requests = append(s.requests, r)
	s.mu.Unlock()

	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/plain"}},
		Body:       s.body(r),
		Request:    r,
	}, nil
}

// Requests returns the requests seen so far.
func (s *served) Requests() []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.requests)
}

// record is one log record capture kept.
type record struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

// capture is a slog.Handler that keeps every record, its attributes as text.
type capture struct {
	store *store
	attrs []slog.Attr
}

// store holds what a capture and the handlers derived from it keep.
type store struct {
	mu      sync.Mutex
	records []record
}

// newCapture returns an empty capture.
func newCapture() *capture {
	return &capture{store: &store{}}
}

func (h *capture) Enabled(context.Context, slog.Level) bool { return true }

func (h *capture) Handle(_ context.Context, r slog.Record) error {
	attrs := map[string]string{}

	for _, a := range h.attrs {
		attrs[a.Key] = a.Value.String()
	}

	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.String()

		return true
	})

	h.store.mu.Lock()
	defer h.store.mu.Unlock()

	h.store.records = append(h.store.records, record{level: r.Level, msg: r.Message, attrs: attrs})

	return nil
}

func (h *capture) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &capture{store: h.store, attrs: append(slices.Clip(h.attrs), attrs...)}
}

func (h *capture) WithGroup(string) slog.Handler { return h }

// Records returns the records kept so far.
func (h *capture) Records() []record {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()

	return slices.Clone(h.store.records)
}
