package llmclient

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"time"

	"go.uber.org/fx"
)

// Provider builds a [Model] from a client's [Spec]: the shared settings of its [Config] and [Settings], and the
// Config's Options. It validates the shared settings it can't honour and its own Options, failing with
// [ErrUnsupportedSetting] naming the setting and the provider, and makes no network call. It never reads the
// environment.
type Provider func(spec Spec, p ProviderParams) (Model, error)

// ProviderParams is what a client hands its [Provider] besides the [Spec].
type ProviderParams struct {
	// HTTPClient sends every request. Its Timeout is zero: the client bounds calls itself.
	HTTPClient *http.Client

	// APIKey returns the API key's current value, re-read as a file-backed key rotates. A provider applies it on every
	// call, never once when it's built. It returns the empty string when no key is configured.
	APIKey func() string

	// StreamOnly is set for a client that only streams, so checks that guard non-streaming calls don't apply.
	StreamOnly bool

	// Timeout is the client's resolved bound on a non-streaming call: [Settings].Timeout, or [DefaultTimeout] when
	// that's zero. A provider whose SDK applies its own per-request timeout sets this one instead.
	Timeout time.Duration

	// Embedding is set for an [Embedder], so the provider refuses its chat-only settings, such as a reasoning effort,
	// with [ErrUnsupportedSetting] rather than dropping them.
	Embedding bool
}

// Model is what a [Provider] builds: one model on one host, speaking one provider's API. A [Model] that can embed also
// implements [EmbeddingModel].
type Model interface {
	// Complete sends one call and returns its answer. The request's [Schema], when set, holds the wire form Wire
	// returned. A refusal of the answer returns [ErrContentFiltered] beside a [Response] carrying the usage, and an
	// answer with no choice [ErrNoChoices]. A failure the provider reports, a refusal of the prompt included, is a
	// [*ProviderError] carrying its type and code, so the client gives it its sentinel and fault category.
	Complete(ctx context.Context, req Request) (Response, error)

	// Stream sends one streamed call, hands each piece of answer text to onDelta in order, and returns how it ended. A
	// refusal returns [ErrContentFiltered] beside the usage that arrived, zero for a refusal of the prompt, and an error
	// from onDelta stops reading and is returned. A failure the provider reports is a [*ProviderError]. A finished
	// answer sets the result's Stop, its FinishReason or both: a nil error with neither means the answer didn't finish,
	// and the client fails the call with [ErrStreamIncomplete].
	Stream(ctx context.Context, req Request, onDelta func(string) error) (StreamResult, error)

	// Wire returns schema, a full schema as [llmschema.Wire] takes it, in the form the provider's call carries.
	Wire(schema any) (jsontext.Value, error)

	// Capabilities reports which optional request fields the model takes.
	Capabilities() Capabilities
}

// Capabilities are the optional request fields a [Model] takes.
type Capabilities struct {
	// Logprobs reports whether the model returns token log probabilities.
	Logprobs bool

	// Temperature reports whether the model takes a sampling temperature.
	Temperature bool
}

// EmbeddingModel is a [Model] that embeds text.
type EmbeddingModel interface {
	// Embed returns one vector per input, in order, and the call's usage. A failure the provider reports is a
	// [*ProviderError], so the client gives it its sentinel and fault category.
	Embed(ctx context.Context, inputs []string) ([][]float32, Usage, error)
}

// ProvidersGroup is the fx group tag [ProvideProvider] registers providers into, which [Module] collects.
const ProvidersGroup = `group:"llmclient:providers"`

// providedProvider names a [ProvideProvider] constructor's result inside the private module that registers it.
const providedProvider = `name:"llmclient:provider::provided"`

// providedParams is the registration's input: the Provider a [ProvideProvider] constructor returned.
type providedParams struct {
	fx.In

	Provider Provider `name:"llmclient:provider::provided"`
}

// registration is one provider [ProvideProvider] registered, under its name.
type registration struct {
	name     string
	provider Provider
}

// providerKind is the kind of name a provider is registered under, which each client's [Config.Provider] chooses
// among. Providers aren't instances, so a client may share its provider's name.
const providerKind = "provider"

// ProvideProvider registers the [Provider] constructor returns under name, so a client whose config names it, or
// names none when it's the only one registered, is built through it. The built-in providers register the same way.
// constructor can take any parameters fx can supply, and returns a [Provider], optionally followed by an error. A
// name registered twice fails startup with [ErrDuplicateProvider], whether or not any client uses it, and one that's
// empty or holds a character other than a lowercase letter, a digit, "-" or "_" with [ErrInvalidName]. A client may
// share its provider's name. anns are applied after its own; one that tags or converts the result fails startup.
func ProvideProvider(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	return wiring.Module(
		fx.Provide(
			fx.Private,
			fx.Annotate(constructor, append([]fx.Annotation{fx.ResultTags(providedProvider)}, anns...)...),
		),
		fx.Provide(fx.Annotate(
			func(p providedParams) registration { return registration{name: name, provider: p.Provider} },
			fx.ResultTags(ProvidersGroup),
		)),
	)
}

// registry is every registered [Provider] by name.
type registry map[string]Provider

// registryParams is newRegistry's input.
type registryParams struct {
	fx.In

	Providers []registration `group:"llmclient:providers"`
}

// newRegistry collects the registered providers, failing with [ErrDuplicateProvider] for the first name, in sorted
// order, registered twice.
func newRegistry(p registryParams) (registry, error) {
	regs := slices.SortedFunc(slices.Values(p.Providers), func(a, b registration) int {
		return cmp.Compare(a.name, b.name)
	})

	r := make(registry, len(regs))

	for _, reg := range regs {
		if _, ok := r[reg.name]; ok {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateProvider, reg.name)
		}

		r[reg.name] = reg.provider
	}

	return r, nil
}

// choose returns the provider chosen resolves to among the registered ones, and its name: chosen itself, or the only
// one registered when chosen is empty. It fails as fxwiring's Choose does, with [ErrNothingDeclared],
// [ErrChoiceRequired] or [ErrUndeclared], naming the registered providers.
func (r registry) choose(chosen string) (string, Provider, error) {
	name, err := wiring.Choose(providerKind, "provider", chosen, slices.Collect(maps.Keys(r)))
	if err != nil {
		return "", nil, err
	}

	return name, r[name], nil
}
