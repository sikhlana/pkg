package llmclient_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/llm/llmclient"
)

type injectedEmbedder struct {
	fx.In

	Embedder *llmclient.Embedder `name:"llmclient:client:vectors"`
}

func TestEmbedderEmbedsAndRecords(t *testing.T) {
	t.Parallel()

	usage := llmclient.Usage{InputTokens: 4}
	m := &fakeModel{embed: func(_ context.Context, inputs []string) ([][]float32, llmclient.Usage, error) {
		out := make([][]float32, len(inputs))

		for i := range inputs {
			out[i] = []float32{float32(i), 1}
		}

		return out, usage, nil
	}}
	rec := &spyRecorder{}

	var got injectedEmbedder

	a := app(m,
		llmclient.WithRecorder(rec),
		llmclient.ProvideEmbedder("vectors", func() llmclient.Config { return config("local") }),
		fx.Populate(&got),
	)

	inject(t, a, llmclient.ProvideClient("chat", func() llmclient.Config { return config("local") }))

	vectors, gotUsage, err := got.Embedder.Embed(t.Context(), []string{"a", "b"})
	require.NoError(t, err)

	assert.Equal(t, [][]float32{{0, 1}, {1, 1}}, vectors)
	assert.Equal(t, usage, gotUsage)

	calls := rec.Calls()
	require.Len(t, calls, 1)
	assert.Equal(t, "vectors", calls[0].Client)
	assert.Equal(t, "embeddings", calls[0].Operation)
	assert.Equal(t, usage, calls[0].Usage)
}

func TestEmbedderRefusesAProviderThatCannotEmbed(t *testing.T) {
	t.Parallel()

	a := fx.New(app(&fakeModel{},
		llmclient.ProvideEmbedder("vectors", func() llmclient.Config { return config("local") }),
		fx.Invoke(fx.Annotate(func(*llmclient.Embedder) {}, fx.ParamTags(llmclient.NameTag("vectors")))),
	))

	require.ErrorIs(t, a.Err(), llmclient.ErrUnsupportedSetting)
	assert.Contains(t, a.Err().Error(), "embeddings")
	assert.Contains(t, a.Err().Error(), `"vectors"`)
}

func TestNewEmbedderWorksWithoutFx(t *testing.T) {
	t.Parallel()

	m := &fakeModel{embed: func(context.Context, []string) ([][]float32, llmclient.Usage, error) {
		return [][]float32{{1}}, llmclient.Usage{}, nil
	}}

	e, err := llmclient.NewEmbedder(llmclient.Params{Name: "vectors", Config: config("local"), Provider: m.provider()})
	require.NoError(t, err)

	vectors, _, err := e.Embed(t.Context(), []string{"a"})
	require.NoError(t, err)
	assert.Equal(t, [][]float32{{1}}, vectors)
}

func TestEmbedFailsUnlessEveryInputGetsOneVector(t *testing.T) {
	t.Parallel()

	cases := map[string][][]float32{
		"fewer": {{1}},
		"more":  {{1}, {2}, {3}},
		"nil":   {{1}, nil},
	}

	for name, vectors := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			m := &fakeModel{embed: func(context.Context, []string) ([][]float32, llmclient.Usage, error) {
				return vectors, llmclient.Usage{InputTokens: 2}, nil
			}}

			e, err := llmclient.NewEmbedder(
				llmclient.Params{Name: "vectors", Config: config("local"), Provider: m.provider()},
			)
			require.NoError(t, err)

			got, usage, err := e.Embed(t.Context(), []string{"a", "b"})

			require.ErrorIs(t, err, llmclient.ErrEmbeddingMismatch)
			assert.Nil(t, got)
			assert.Equal(t, int64(2), usage.InputTokens)
		})
	}
}

func TestEmbedWithNoInputsSendsNothing(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		m := &fakeModel{embed: func(context.Context, []string) ([][]float32, llmclient.Usage, error) {
			return nil, llmclient.Usage{}, errors.New("400: input is empty")
		}}
		rec := &spyRecorder{}

		cfg := config("local")
		cfg.RequestsPerMinute = 1

		e, err := llmclient.NewEmbedder(
			llmclient.Params{Name: "vectors", Config: cfg, Provider: m.provider(), Recorder: rec},
		)
		require.NoError(t, err)

		start := time.Now()

		for range 2 {
			vectors, usage, embedErr := e.Embed(t.Context(), nil)
			require.NoError(t, embedErr)
			assert.Empty(t, vectors)
			assert.Zero(t, usage)
		}

		assert.Equal(t, start, time.Now())
		assert.Empty(t, m.Requests())
		assert.Empty(t, rec.Calls())
	})
}

func TestEmbedderRefusesChatOnlySettings(t *testing.T) {
	t.Parallel()

	m := &fakeModel{embed: func(context.Context, []string) ([][]float32, llmclient.Usage, error) {
		return nil, llmclient.Usage{}, nil
	}}

	cfg := config("local")
	cfg.MaxOutputTokens = 100

	_, err := llmclient.NewEmbedder(llmclient.Params{Name: "vectors", Config: cfg, Provider: m.provider()})

	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
	assert.Contains(t, err.Error(), "max_output_tokens")

	cfg.MaxOutputTokens = 0

	_, err = llmclient.NewEmbedder(llmclient.Params{Name: "vectors", Config: cfg, Provider: m.provider()})
	require.NoError(t, err)
	assert.True(t, m.params.Embedding)

	_, err = llmclient.New(llmclient.Params{Name: "chat", Config: cfg, Provider: m.provider()})
	require.NoError(t, err)
	assert.False(t, m.params.Embedding)
}
