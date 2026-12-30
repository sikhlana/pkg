package openai_test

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
	"go.saifmahmud.name/pkg/llm/llmclient/openai"
)

// received is one request a fake host saw.
type received struct {
	path   string
	header http.Header
	body   map[string]any
	raw    string
}

// host is a fake OpenAI-compatible host that answers every request with respond.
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

// sse returns a respond func writing each event as a server-sent event, then [DONE].
func sse(events ...string) func(http.ResponseWriter, received) {
	return unmarked(append(events, "[DONE]")...)
}

// unmarked returns a respond func writing each event as a server-sent event, then ending the response cleanly with no
// [DONE].
func unmarked(events ...string) func(http.ResponseWriter, received) {
	return func(w http.ResponseWriter, _ received) {
		w.Header().Set("Content-Type", "text/event-stream")

		for _, e := range events {
			_, _ = io.WriteString(w, "data: "+e+"\n\n")
		}
	}
}

// config returns a Spec for the openai provider against h, with nothing else set.
func config(h *host) llmclient.Spec {
	return llmclient.Spec{Config: llmclient.Config{Provider: "openai", Model: "gpt-test", BaseURL: h.URL + "/v1"}}
}

// client builds a client for spec through the openai provider.
func client(t *testing.T, spec llmclient.Spec, hc *http.Client) *llmclient.Client {
	t.Helper()

	c, err := llmclient.New(llmclient.Params{Name: "chat", Spec: spec, Provider: openai.New, HTTPClient: hc})
	require.NoError(t, err)

	return c
}

// ask is a request of one user message.
func ask(text string) llmclient.Request {
	return llmclient.Request{Messages: []llmclient.Message{llmclient.UserMessage(text)}}
}

// completion is a Chat Completions response with one choice.
func completion(content, finish string) string {
	return `{"id":"c1","object":"chat.completion","created":1,"model":"gpt-test","choices":[{"index":0,` +
		`"message":{"role":"assistant","content":` + quote(content) + `},"finish_reason":"` + finish + `",` +
		`"logprobs":null}],"usage":{"prompt_tokens":20,"completion_tokens":5,"total_tokens":25,` +
		`"prompt_tokens_details":{"cached_tokens":8},"completion_tokens_details":{"reasoning_tokens":2}}}`
}

// quote returns s as a JSON string.
func quote(s string) string {
	raw, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}

	return string(raw)
}

// failWith returns a respond func answering status with OpenAI's error body under code.
func failWith(status int, code string) func(http.ResponseWriter, received) {
	return func(w http.ResponseWriter, _ received) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"error":{"message":"your prompt was: secret","type":"invalid_request_error",`+
			`"param":null,"code":`+quote(code)+`}}`)
	}
}

// noRetries returns a Spec against h with the SDK's retries off.
func noRetries(h *host) llmclient.Spec {
	spec := config(h)
	spec.MaxRetries = new(0)

	return spec
}

// assertCategory checks err matches sentinel with category and code.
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
