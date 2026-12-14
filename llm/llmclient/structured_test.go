package llmclient_test

//go:generate sh -c "cd testdata && buf generate && mv gen/acme/llmclient/v1/messages.pb.go ../messages_test.go && rm -r gen"

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.saifmahmud.name/pkg/llm/llmclient"
	"go.saifmahmud.name/pkg/llm/llmschema"
	"go.saifmahmud.name/pkg/llm/llmschema/protobuf"
)

type summary struct {
	Summary string `json:"summary"`
}

type classification struct {
	Category string `json:"category"`
}

type labelled struct {
	Labels map[string]string `json:"labels"`
}

type item struct {
	Name string `json:"name"`
}

type page[T any] struct {
	Items []T `json:"items"`
}

// once is the usage every fake answer reports.
var once = llmclient.Usage{InputTokens: 10, OutputTokens: 5}

func TestStructuredDecodesAValidAnswer(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: answers(once, `{"summary":"ok"}`)}
	rec := &spyRecorder{}

	got, usage, err := llmclient.Structured[summary](t.Context(), newClient(t, m, config("local"), rec), ask("hi"))
	require.NoError(t, err)

	assert.Equal(t, summary{Summary: "ok"}, got)
	assert.Equal(t, once, usage)

	reqs := m.Requests()
	require.Len(t, reqs, 1)
	require.NotNil(t, reqs[0].Schema)
	assert.Equal(t, "summary", reqs[0].Schema.Name)
	assert.Len(t, rec.Calls(), 1)
}

func TestStructuredRetriesOnceWithTheViolations(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: answers(once, `{}`, `{"summary":"fixed"}`)}
	rec := &spyRecorder{}
	c := newClient(t, m, config("local"), rec)

	req := ask("hi")
	req.System = "be brief"
	req.IdempotencyKey = "call-1"

	got, usage, err := llmclient.Structured[summary](t.Context(), c, req)
	require.NoError(t, err)

	assert.Equal(t, summary{Summary: "fixed"}, got)
	assert.Equal(t, llmclient.Usage{InputTokens: 20, OutputTokens: 10}, usage)

	reqs := m.Requests()
	require.Len(t, reqs, 2)
	assert.Equal(t, "call-1", reqs[0].IdempotencyKey)
	assert.Equal(t, "call-1-retry", reqs[1].IdempotencyKey)
	assert.Equal(t, "be brief", reqs[1].System)
	assert.Equal(t, reqs[0].Schema, reqs[1].Schema)

	retry := reqs[1].Messages
	require.Len(t, retry, 3)
	assert.Equal(t, llmclient.UserMessage("hi"), retry[0])
	assert.Equal(t, llmclient.AssistantMessage("{}"), retry[1])
	assert.Equal(t, llmclient.RoleUser, retry[2].Role)
	assert.Regexp(
		t,
		`^Your answer didn't match the schema:\n.*summary.*\nAnswer again with JSON only\.$`,
		retry[2].Text,
	)

	calls := rec.Calls()
	require.Len(t, calls, 2)
	assert.Equal(t, 1, calls[0].Attempt)
	assert.Equal(t, 2, calls[1].Attempt)
	assert.Equal(t, once, calls[0].Usage)
	assert.Equal(t, once, calls[1].Usage)
}

func TestStructuredUsesTheCallersSchema(t *testing.T) {
	t.Parallel()

	schema, err := llmschema.Reflect[classification]()
	require.NoError(t, err)
	require.NoError(t, llmschema.SetEnum(schema, []string{"news", "sport"}, "category"))

	m := &fakeModel{complete: answers(once, `{"category":"weather"}`, `{"category":"sport"}`)}

	req := ask("classify")
	req.Schema = &llmclient.Schema{Name: "category", Schema: schema}

	got, _, err := llmclient.Structured[classification](t.Context(), newClient(t, m, config("local"), nil), req)
	require.NoError(t, err)

	assert.Equal(t, classification{Category: "sport"}, got)

	reqs := m.Requests()
	require.Len(t, reqs, 2)
	assert.Equal(t, "category", reqs[0].Schema.Name)
	assert.Contains(t, reqs[1].Messages[2].Text, "/category")
}

func TestStructuredFailsAfterTwoViolations(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: answers(once, `{}`)}

	_, usage, err := llmclient.Structured[summary](t.Context(), newClient(t, m, config("local"), nil), ask("hi"))

	require.ErrorIs(t, err, llmclient.ErrInvalidAnswer)

	violations, ok := errors.AsType[*llmschema.ValidationError](err)
	require.True(t, ok)
	require.NotEmpty(t, violations.Violations)
	assert.Equal(t, llmclient.Usage{InputTokens: 20, OutputTokens: 10}, usage)
	assert.Len(t, m.Requests(), 2)
}

func TestStructuredDecodesAProtoAnswer(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: answers(once, `{"summary":"call","email":"a@example.com","phone":null}`)}

	got, _, err := llmclient.Structured[*Contact](t.Context(), newClient(t, m, config("local"), nil), contactRequest(t))
	require.NoError(t, err)

	assert.True(t, proto.Equal(&Contact{Summary: "call", Reach: &Contact_Email{Email: "a@example.com"}}, got))
	assert.Len(t, m.Requests(), 1)
}

func TestStructuredRetriesAProtoOneofSetTwice(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: answers(once,
		`{"summary":"call","email":"a@example.com","phone":"123"}`,
		`{"summary":"call","email":null,"phone":"123"}`,
	)}

	got, _, err := llmclient.Structured[*Contact](t.Context(), newClient(t, m, config("local"), nil), contactRequest(t))
	require.NoError(t, err)

	assert.True(t, proto.Equal(&Contact{Summary: "call", Reach: &Contact_Phone{Phone: "123"}}, got))

	reqs := m.Requests()
	require.Len(t, reqs, 2)
	assert.Contains(t, reqs[1].Messages[2].Text, "oneof")
}

func TestStructuredFailsATruncatedAnswerWithoutARetry(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: func(context.Context, llmclient.Request) (llmclient.Response, error) {
		return llmclient.Response{Text: `{"summ`, Stop: llmclient.StopLength, Usage: once}, nil
	}}

	_, usage, err := llmclient.Structured[summary](t.Context(), newClient(t, m, config("local"), nil), ask("hi"))

	require.ErrorIs(t, err, llmclient.ErrTruncated)
	assert.Equal(t, once, usage)
	assert.Len(t, m.Requests(), 1)
}

func TestStructuredDoesNotRetryAProviderError(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: func(context.Context, llmclient.Request) (llmclient.Response, error) {
		return llmclient.Response{Stop: llmclient.StopContentFilter, Usage: once}, llmclient.ErrContentFiltered
	}}
	rec := &spyRecorder{}

	_, usage, err := llmclient.Structured[summary](t.Context(), newClient(t, m, config("local"), rec), ask("hi"))

	require.ErrorIs(t, err, llmclient.ErrContentFiltered)
	assert.Equal(t, once, usage)
	assert.Len(t, m.Requests(), 1)

	calls := rec.Calls()
	require.Len(t, calls, 1)
	require.ErrorIs(t, calls[0].Err, llmclient.ErrContentFiltered)
}

func TestStructuredSendsNothingForAnUnshapeableType(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}

	_, _, err := llmclient.Structured[labelled](t.Context(), newClient(t, m, config("local"), nil), ask("hi"))

	require.ErrorIs(t, err, llmschema.ErrOpenObject)
	assert.Empty(t, m.Requests())
}

func TestStructuredRefusesTools(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}

	req := ask("hi")
	req.Tools = []llmclient.Tool{{Name: "lookup"}}

	_, _, err := llmclient.Structured[summary](t.Context(), newClient(t, m, config("local"), nil), req)

	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
	assert.Empty(t, m.Requests())
}

func TestStructuredDerivesASanitisedSchemaName(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: answers(once, `{"items":[{"name":"a"}]}`)}

	got, _, err := llmclient.Structured[page[item]](t.Context(), newClient(t, m, config("local"), nil), ask("hi"))
	require.NoError(t, err)

	assert.Equal(t, page[item]{Items: []item{{Name: "a"}}}, got)

	name := m.Requests()[0].Schema.Name
	assert.Regexp(t, `^page_[a-zA-Z0-9_-]{1,59}$`, name)
	assert.LessOrEqual(t, len(name), 64)
}

func TestStructuredRefusesAnInvalidSchemaName(t *testing.T) {
	t.Parallel()

	schema, err := llmschema.Reflect[summary]()
	require.NoError(t, err)

	m := &fakeModel{}

	req := ask("hi")
	req.Schema = &llmclient.Schema{Name: "my summary", Schema: schema}

	_, _, err = llmclient.Structured[summary](t.Context(), newClient(t, m, config("local"), nil), req)

	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
	assert.Empty(t, m.Requests())
}

// contactRequest is a request whose schema is Contact's, from FromProto.
func contactRequest(t *testing.T) llmclient.Request {
	t.Helper()

	schema, err := protobuf.FromProto((&Contact{}).ProtoReflect().Descriptor(), nil)
	require.NoError(t, err)

	req := ask("who to call?")
	req.Schema = &llmclient.Schema{Name: "contact", Schema: schema}

	return req
}

func TestStructuredSendsNothingForASchemaThatDoesNotCompile(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: answers(once, `{"summary":"ok"}`)}

	req := ask("hi")
	req.Schema = &llmclient.Schema{Name: "summary", Schema: jsontext.Value(`{"type":"object","properties":` +
		`{"summary":{"type":"string","pattern":"("}},"required":["summary"],"additionalProperties":false}`)}

	_, _, err := llmclient.Structured[summary](t.Context(), newClient(t, m, config("local"), nil), req)

	require.ErrorIs(t, err, llmschema.ErrInvalidSchema)
	assert.Empty(t, m.Requests())
}

func TestStructuredBuildsAProtoSchemaFromItsDescriptor(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: answers(once, `{"title":"launch","at":"2026-12-14T10:00:00Z"}`)}

	got, _, err := llmclient.Structured[*Event](t.Context(), newClient(t, m, config("local"), nil), ask("when?"))
	require.NoError(t, err)

	assert.True(
		t,
		proto.Equal(&Event{Title: "launch", At: timestamppb.New(time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC))}, got),
	)

	reqs := m.Requests()
	require.Len(t, reqs, 1)
	assert.Equal(t, "Event", reqs[0].Schema.Name)
	assert.Contains(
		t,
		string(reqs[0].Schema.Schema.(jsontext.Value)),
		`"date-time"`,
	) //nolint:forcetypeassert // wire form.
}

func TestStructuredRecordsEachAttemptsOutcome(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		texts []string
		stop  llmclient.Stop
		want  []error
		types []string
	}{
		"invalid twice": {
			texts: []string{`{}`, `{}`},
			want:  []error{llmclient.ErrInvalidAnswer, llmclient.ErrInvalidAnswer},
			types: []string{"invalid_answer", "invalid_answer"},
		},
		"fixed on retry": {
			texts: []string{`{}`, `{"summary":"ok"}`},
			want:  []error{llmclient.ErrInvalidAnswer, nil},
			types: []string{"invalid_answer", ""},
		},
		"truncated": {
			texts: []string{`{"su`},
			stop:  llmclient.StopLength,
			want:  []error{llmclient.ErrTruncated},
			types: []string{"truncated"},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			next := 0
			m := &fakeModel{complete: func(context.Context, llmclient.Request) (llmclient.Response, error) {
				text := tc.texts[next]
				next++

				return llmclient.Response{Text: text, Stop: cmpOr(tc.stop, llmclient.StopEnd), Usage: once}, nil
			}}
			rec := &spyRecorder{}
			tel := newTelemetryRecorder()

			c, err := llmclient.New(llmclient.Params{
				Name: "chat", Config: config("local"), Provider: m.provider(), Recorder: rec, TracerProvider: tel.tp,
			})
			require.NoError(t, err)

			_, _, _ = llmclient.Structured[summary](t.Context(), c, ask("hi"))

			calls := rec.Calls()
			spans := tel.spans.Ended()

			require.Len(t, calls, len(tc.want))
			require.Len(t, spans, len(tc.want))

			for i, want := range tc.want {
				assert.Equal(t, once, calls[i].Usage)

				if want == nil {
					require.NoError(t, calls[i].Err)
					assert.Equal(t, codes.Unset, spans[i].Status().Code)

					continue
				}

				require.ErrorIs(t, calls[i].Err, want)
				assert.Equal(t, codes.Error, spans[i].Status().Code)
				assert.Equal(t, tc.types[i], attrs(spans[i].Attributes())["error.type"])
			}
		})
	}
}

// cmpOr returns s, or fallback when s is empty.
func cmpOr(s, fallback llmclient.Stop) llmclient.Stop {
	if s == "" {
		return fallback
	}

	return s
}
