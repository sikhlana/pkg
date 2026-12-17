package anthropic_test

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/llm/llmclient"
	"go.saifmahmud.name/pkg/llm/llmclient/anthropic"
)

// received is one request a fake host saw.
type received struct {
	path   string
	header http.Header
	body   map[string]any
	raw    string
}

// host is a fake Messages-API host that answers every request with respond.
type host struct {
	*httptest.Server

	mu       sync.Mutex
	requests []received
	respond  func(w http.ResponseWriter, r received)
}

// newHost starts a host answering with respond.
func newHost(t *testing.T, respond func(w http.ResponseWriter, r received)) *host {
	t.Helper()

	h := &host{respond: respond}
	h.Server = httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(h.Close)

	return h
}

func (h *host) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)

	var body map[string]any

	_ = json.Unmarshal(raw, &body)

	rec := received{path: r.URL.Path, header: r.Header.Clone(), body: body, raw: string(raw)}

	h.mu.Lock()
	h.requests = append(h.requests, rec)
	h.mu.Unlock()

	h.respond(w, rec)
}

// Requests returns the requests seen so far.
func (h *host) Requests() []received {
	h.mu.Lock()
	defer h.mu.Unlock()

	return slices.Clone(h.requests)
}

// reply returns a respond func writing body as JSON.
func reply(body string) func(http.ResponseWriter, received) {
	return func(w http.ResponseWriter, _ received) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}
}

// sse returns a respond func writing each event as a server-sent event named by its type.
func sse(events ...string) func(http.ResponseWriter, received) {
	return func(w http.ResponseWriter, _ received) {
		w.Header().Set("Content-Type", "text/event-stream")

		for _, e := range events {
			var head struct {
				Type string `json:"type"`
			}

			_ = json.Unmarshal([]byte(e), &head)
			_, _ = io.WriteString(w, "event: "+head.Type+"\ndata: "+e+"\n\n")
		}
	}
}

// config returns a Spec for the anthropic provider against h, with nothing else set.
func config(h *host) llmclient.Spec {
	return llmclient.Spec{Config: llmclient.Config{Provider: "anthropic", Model: "claude-test", BaseURL: h.URL}}
}

// client builds a client for spec through the anthropic provider.
func client(t *testing.T, spec llmclient.Spec, hc *http.Client) *llmclient.Client {
	t.Helper()

	c, err := llmclient.New(llmclient.Params{Name: "chat", Spec: spec, Provider: anthropic.New, HTTPClient: hc})
	require.NoError(t, err)

	return c
}

// ask is a request of one user message.
func ask(text string) llmclient.Request {
	return llmclient.Request{Messages: []llmclient.Message{llmclient.UserMessage(text)}}
}

// message is a Messages response with one text block, cache reads and writes included in its usage.
func message(text, stopReason string) string {
	return `{"id":"msg_1","type":"message","role":"assistant","model":"claude-test",` +
		`"content":[{"type":"text","text":` + quote(text) + `}],"stop_reason":"` + stopReason + `",` +
		`"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":30,` +
		`"cache_creation_input_tokens":20,"output_tokens_details":{"thinking_tokens":2}}}`
}

// quote returns s as a JSON string.
func quote(s string) string {
	raw, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}

	return string(raw)
}

// failWith returns a respond func answering status with Anthropic's error body of errorType.
func failWith(status int, errorType string) func(http.ResponseWriter, received) {
	return func(w http.ResponseWriter, _ received) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":`+quote(errorType)+`,`+
			`"message":"your prompt was: secret"}}`)
	}
}

// noRetries returns a Spec against h with the SDK's retries off.
func noRetries(h *host) llmclient.Spec {
	spec := config(h)
	spec.MaxRetries = new(0)

	return spec
}

// assertCategory checks err matches sentinel with category and code, and its message holds no part of the body.
func assertCategory(t *testing.T, err, sentinel error, category faults.Category, code string) {
	t.Helper()

	require.ErrorIs(t, err, sentinel)

	got, ok := faults.CategoryOf(err)
	require.True(t, ok, "no category on %v", err)
	assert.Equal(t, category, got)

	gotCode, ok := faults.CodeOf(err)
	require.True(t, ok)
	assert.Equal(t, code, gotCode)

	assert.NotContains(t, err.Error(), "secret")
}
