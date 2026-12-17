package llmclient_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/llm/llmclient"
)

func TestCustomProviderIsUsedAndRecorded(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: answers(llmclient.Usage{InputTokens: 7, OutputTokens: 3}, "hi")}
	rec := &spyRecorder{}

	c := inject(t, app(m,
		llmclient.WithRecorder(rec),
		llmclient.ProvideClient("chat", func() llmclient.Spec { return config("local") }),
	))

	resp, err := c.Complete(
		t.Context(),
		llmclient.Request{Messages: []llmclient.Message{llmclient.UserMessage("hello")}},
	)
	require.NoError(t, err)

	assert.Equal(t, "hi", resp.Text)
	require.Len(t, m.Requests(), 1)
	assert.Equal(t, "m-1", m.spec.Config.Model)

	calls := rec.Calls()
	require.Len(t, calls, 1)
	assert.Equal(t, llmclient.Call{
		Client:    "chat",
		Provider:  "local",
		Model:     "m-1",
		Operation: "chat",
		Usage:     llmclient.Usage{InputTokens: 7, OutputTokens: 3},
		Duration:  calls[0].Duration,
		Attempt:   1,
	}, calls[0])
}

func TestDuplicateProviderFailsWithoutAClient(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}

	a := fx.New(app(m, llmclient.ProvideProvider("local", func() llmclient.Provider { return m.provider() })))

	require.ErrorIs(t, a.Err(), llmclient.ErrDuplicateProvider)
	assert.Contains(t, a.Err().Error(), `"local"`)
}

func TestProvideProviderRefusesAnInvalidName(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}

	a := fx.New(
		fx.NopLogger,
		httpclient.Module,
		llmclient.Module,
		llmclient.ProvideProvider("lo:cal", func() llmclient.Provider { return m.provider() }),
	)

	require.ErrorIs(t, a.Err(), llmclient.ErrInvalidName)
	assert.Contains(t, a.Err().Error(), `"lo:cal"`)
}

func TestProvideProviderRefusesADot(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}

	a := fx.New(
		fx.NopLogger,
		httpclient.Module,
		llmclient.Module,
		llmclient.ProvideProvider("local.v2", func() llmclient.Provider { return m.provider() }),
	)

	require.ErrorIs(t, a.Err(), llmclient.ErrInvalidName)
	assert.Contains(t, a.Err().Error(), `"local.v2"`)
}

func TestProvideProviderTakesAnnotations(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}

	c := inject(t,
		fx.NopLogger,
		httpclient.Module,
		llmclient.Module,
		fx.Supply(fx.Annotate("m-2", fx.ResultTags(`name:"model"`))),
		llmclient.ProvideProvider("tagged",
			func(model string) llmclient.Provider {
				return func(spec llmclient.Spec, p llmclient.ProviderParams) (llmclient.Model, error) {
					spec.Config.Model = model

					return m.provider()(spec, p)
				}
			},
			fx.ParamTags(`name:"model"`),
		),
		llmclient.ProvideClient("chat", func() llmclient.Spec { return config("tagged") }),
	)

	require.NotNil(t, c)
	assert.Equal(t, "m-2", m.spec.Config.Model)
}
