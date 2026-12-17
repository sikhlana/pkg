package llmclient

import (
	"context"
	"fmt"

	"go.uber.org/fx"
)

// Embedder is a named embedding client for one model on one host. Every method is safe for concurrent use.
type Embedder struct {
	*core

	model EmbeddingModel
}

// NewEmbedder builds an embedder from p without fx, as [New] builds a client, telling the provider through
// [ProviderParams.Embedding]. A Settings.MaxOutputTokens, which an embedding call can't take, fails with
// [ErrUnsupportedSetting]. A provider whose [Model] doesn't implement [EmbeddingModel] fails with
// [ErrUnsupportedSetting] naming the provider.
func NewEmbedder(p Params) (*Embedder, error) {
	return newEmbedder(p, buildMode{embedding: true})
}

// newEmbedder is [NewEmbedder] under mode.
func newEmbedder(p Params, mode buildMode) (*Embedder, error) {
	c, model, err := build(p, mode)
	if err != nil {
		return nil, err
	}

	em, ok := model.(EmbeddingModel)

	if !ok {
		return nil, fmt.Errorf("%w: embeddings on provider %s for client %q", ErrUnsupportedSetting, c.provider, c.name)
	}

	return &Embedder{core: c, model: em}, nil
}

// ProvideEmbedder provides the embedder name under [NameTag](name), built with [NewEmbedder] from the [Spec]
// constructor returns, as [ProvideClient] builds a client: through the provider its [Config] names, or the only
// registered one, and an http/httpclient client of the same name. [Embedder] and client names share one namespace. A
// provider whose [Model] can't embed fails startup with [ErrUnsupportedSetting]. anns are applied after its own; one
// that tags or converts the result fails startup.
func ProvideEmbedder(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return provideNamed(name, constructor, anns, func(p Params, reg registry) (*Embedder, error) {
		return newEmbedder(p, buildMode{embedding: true, registry: reg})
	})
}

// Embed returns one vector per input, in order, and the call's usage, bounded by the embedder's timeout. The call is
// recorded as an embeddings operation. No inputs returns no vectors and zero usage at once, without pacing, sending or
// recording a call.
func (e *Embedder) Embed(ctx context.Context, inputs []string) ([][]float32, Usage, error) {
	if len(inputs) == 0 {
		return [][]float32{}, Usage{}, nil
	}

	if err := e.pace(ctx); err != nil {
		return nil, Usage{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	ctx, end := e.begin(ctx, operationEmbeddings)

	vectors, usage, err := e.model.Embed(ctx, inputs)
	if err == nil {
		err = matchInputs(vectors, len(inputs))
	}

	err = classify(err)

	end(outcome{attempt: 1, usage: usage, err: err})

	if err != nil {
		return nil, usage, err
	}

	return vectors, usage, nil
}

// matchInputs returns [ErrEmbeddingMismatch] unless vectors holds one non-nil vector for each of n inputs.
func matchInputs(vectors [][]float32, n int) error {
	if len(vectors) != n {
		return fmt.Errorf("%w: %d vectors for %d inputs", ErrEmbeddingMismatch, len(vectors), n)
	}

	for i, v := range vectors {
		if v == nil {
			return fmt.Errorf("%w: no vector for input %d", ErrEmbeddingMismatch, i)
		}
	}

	return nil
}
