package llmclient

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"golang.org/x/time/rate"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/fx/fxwiring"
	"go.saifmahmud.name/pkg/http/httpclient"
)

// The operations a [Call] records.
const (
	operationChat       = "chat"
	operationEmbeddings = "embeddings"
)

// NameTag returns the fx name tag [ProvideClient], [ProvideStreamClient] and [ProvideEmbedder] provide the client or
// embedder name under, for injecting it with fx.ParamTags or a name struct tag.
func NameTag(name string) string {
	return wiring.NameTag("client", name)
}

// Params is what [New] and [NewEmbedder] build from: every field a plain value a caller can fill in without fx.
type Params struct {
	// Name names the client in errors, records and telemetry. It's non-empty, with only lowercase letters, digits, "-"
	// and "_".
	Name string

	// Spec is the client's operator config and developer settings, checked by [New].
	Spec Spec

	// Provider builds the client's [Model] from the Spec. Spec.Config.Provider names it in telemetry and errors, as
	// given: unlike a client under fx, whose unset provider resolves to the only registered one, a client built here
	// with no provider in its config is labelled with none. Nil fails with [ErrNothingDeclared].
	Provider Provider

	// HTTPClient sends the provider's requests. The provider gets a copy with Timeout zero, since Settings.Timeout
	// bounds calls and an HTTP timeout would cut every stream. Nil builds one from the Spec's HTTP config and settings
	// through httpclient, named for the client and instrumented through TracerProvider and MeterProvider.
	HTTPClient *http.Client

	// TracerProvider and MeterProvider record a span and the gen_ai client metrics for every call. Each one absent is a
	// no-op, never OpenTelemetry's global.
	TracerProvider trace.TracerProvider
	MeterProvider  metric.MeterProvider

	// Recorder receives every call when it's set.
	Recorder Recorder

	// Logger receives the API key's records as a file-backed key rotates, with the client's name. Nil discards them.
	Logger *slog.Logger

	// StreamOnly builds a client that only streams: [Client.Complete] fails with [ErrStreamOnly], and the provider
	// skips the checks that guard non-streaming calls.
	StreamOnly bool
}

// core is what a [Client] and an [Embedder] share: the model, its pacing, its bound and its recording.
type core struct {
	name     string
	provider string
	modelID  string
	timeout  time.Duration
	limiter  *rate.Limiter
	recorder Recorder
	telemetry
}

// buildMode is what build is building, and where its provider comes from.
type buildMode struct {
	// embedding builds an embedder.
	embedding bool

	// registry, set on the fx path, supplies the provider the Config names, or the only one registered when it names
	// none, chosen once the Spec is checked.
	registry registry
}

// build checks p and builds its [Model], returning it beside the core that wraps it. The Spec is checked here on both
// paths, standalone and fx, so a problem with it reports the same configvalidator errors either way.
func build(p Params, mode buildMode) (*core, Model, error) {
	if err := wiring.CheckName(p.Name); err != nil {
		return nil, nil, err
	}

	spec := p.Spec

	if err := spec.validate(); err != nil {
		return nil, nil, fmt.Errorf("validating spec of client %q: %w", p.Name, err)
	}

	if mode.registry != nil {
		name, provider, err := mode.registry.choose(spec.Config.Provider)
		if err != nil {
			return nil, nil, fmt.Errorf("building client %q: %w", p.Name, err)
		}

		spec.Config.Provider, p.Provider = name, provider
	}

	if p.Provider == nil {
		return nil, nil, fmt.Errorf("building client %q: %w: no provider given", p.Name, ErrNothingDeclared)
	}

	if spec.HTTP.Timeout != 0 {
		return nil, nil, fmt.Errorf(
			"%w: Settings.HTTP.Timeout on client %q, whose timeout bounds calls",
			ErrUnsupportedSetting,
			p.Name,
		)
	}

	if mode.embedding && spec.MaxOutputTokens != 0 {
		return nil, nil, fmt.Errorf("%w: Settings.MaxOutputTokens on embedder %q", ErrUnsupportedSetting, p.Name)
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	apiKey, err := openKey(spec.Config.APIKey, p.Name, logger)
	if err != nil {
		return nil, nil, fmt.Errorf("opening api key of client %q: %w", p.Name, err)
	}

	hc, err := p.untimedClient(spec)
	if err != nil {
		return nil, nil, fmt.Errorf("building the http client of client %q: %w", p.Name, err)
	}

	model, err := p.Provider(spec, ProviderParams{
		HTTPClient: hc,
		APIKey:     apiKey,
		StreamOnly: p.StreamOnly,
		Embedding:  mode.embedding,
		Timeout:    spec.timeout(),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("building client %q: %w", p.Name, err)
	}

	tel, err := newTelemetry(p.TracerProvider, p.MeterProvider)
	if err != nil {
		return nil, nil, fmt.Errorf("instrumenting client %q: %w", p.Name, err)
	}

	c := &core{
		name:      p.Name,
		provider:  spec.Config.Provider,
		modelID:   spec.Config.Model,
		timeout:   spec.timeout(),
		limiter:   newLimiter(spec.Config.RequestsPerMinute),
		recorder:  p.Recorder,
		telemetry: tel,
	}

	return c, model, nil
}

// untimedClient returns a copy of p.HTTPClient with Timeout zero, or with none given, one built from spec's HTTP config
// and settings through httpclient's Provider under the client's name, instrumented through p's providers, so a client
// built without fx still takes its TLS and proxy from config, its pool settings from its Settings, and nothing from
// the environment.
func (p Params) untimedClient(spec Spec) (*http.Client, error) {
	given := p.HTTPClient

	if given == nil {
		built, err := httpclient.NewProvider(httpclient.ProviderParams{
			Logger:         p.Logger,
			TracerProvider: p.TracerProvider,
			MeterProvider:  p.MeterProvider,
		})(httpSpec(spec), httpclient.WithName(p.Name))
		if err != nil {
			return nil, err
		}

		given = built
	}

	hc := *given
	hc.Timeout = 0

	return &hc, nil
}

// encodeTools returns a copy of tools with their parameters as JSON text, or [ErrUnsupportedSetting] when a tool's
// aren't a JSON object.
func encodeTools(tools []Tool) ([]Tool, error) {
	out := slices.Clone(tools)

	for i, t := range out {
		raw, err := t.ParametersJSON()
		if err != nil {
			return nil, err
		}

		if raw.Kind() != '{' {
			return nil, fmt.Errorf("%w: parameters of tool %s aren't a JSON object", ErrUnsupportedSetting, t.Name)
		}

		out[i].Parameters = raw
	}

	return out, nil
}

// openKey returns a function giving the API key's current value, re-read as a file-backed key rotates, or the empty
// string when no key is set.
func openKey(v configvalue.String, name string, logger *slog.Logger) (func() string, error) {
	if !v.IsSet() {
		return func() string { return "" }, nil
	}

	r, err := v.Open(configvalue.Options[string]{
		Name:   "api key",
		Attrs:  []slog.Attr{slog.String("client", name)},
		Logger: logger,
		Check:  checkKey,
	})
	if err != nil {
		return nil, err
	}

	// configvalue checks refreshes only, so a key that's empty when the client is built is checked here.
	if err = checkKey(r.Get(context.Background())); err != nil {
		return nil, err
	}

	// The context only carries the reloader's records, and no caller's context reaches a provider's key lookup.
	return func() string { return r.Get(context.Background()) }, nil
}

// checkKey rejects a rotated key that's empty, such as a file read mid-write, so the last good key stays in use.
func checkKey(key string) error {
	if strings.TrimSpace(key) == "" {
		return ErrEmptyAPIKey
	}

	return nil
}

// newLimiter returns the limiter that paces requestsPerMinute calls with a burst of 1, or nil for no pacing.
func newLimiter(requestsPerMinute int) *rate.Limiter {
	if requestsPerMinute == 0 {
		return nil
	}

	return rate.NewLimiter(rate.Every(time.Minute/time.Duration(requestsPerMinute)), 1)
}

// pace waits for the client's next call to be due. It returns the context's error when the context ends first, and an
// error matching [context.DeadlineExceeded] at once when the wait would outlast the context's deadline.
func (c *core) pace(ctx context.Context) error {
	if c.limiter == nil {
		return nil
	}

	if err := c.limiter.Wait(ctx); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}

		// The limiter refuses at once a wait that would outlast the deadline, with an error of its own.
		if _, ok := ctx.Deadline(); ok {
			return fmt.Errorf("waiting for client %q's request rate: %w", c.name, context.DeadlineExceeded)
		}

		return fmt.Errorf("waiting for client %q's request rate: %w", c.name, err)
	}

	return nil
}

// Client is a named client for one model on one host. Every method is safe for concurrent use.
type Client struct {
	*core

	model      Model
	streamOnly bool
}

// New builds a client from p without fx, making no network call. It fails, naming the client, with [ErrInvalidName],
// configvalidator errors for a missing model or a negative setting, every problem with the Spec reported together,
// [ErrNothingDeclared] for no [Params.Provider], [ErrUnsupportedSetting] for a nonzero Settings.HTTP.Timeout or a
// setting the provider can't honour, or the API key's opening error.
func New(p Params) (*Client, error) {
	return newClient(p, buildMode{})
}

// newClient is [New] under mode.
func newClient(p Params, mode buildMode) (*Client, error) {
	c, model, err := build(p, mode)
	if err != nil {
		return nil, err
	}

	return &Client{core: c, model: model, streamOnly: p.StreamOnly}, nil
}

// ProvideClient provides the client name under [NameTag](name), built with [New] from the [Spec] constructor returns,
// through the provider its [Config.Provider] names, or the only registered one when it names none. It composes
// [httpclient.ProvideClient](name, ...) from the Spec's HTTP config and settings, so an app's
// [httpclient.ProvideMiddleware](name, ...) sees every request, and takes the graph's [*slog.Logger],
// [trace.TracerProvider], [metric.MeterProvider] and [Recorder] when it has them. The whole Spec is checked before
// either client is built. constructor can take any parameters fx can supply, and returns a Spec, optionally followed
// by an error; one returning anything else, a bare [Config] included, fails startup in every command with
// [ErrInvalidBuild]. A provider nobody registered fails startup with [ErrUndeclared], an unset one among several with
// [ErrChoiceRequired], and any client with no provider registered with [ErrNothingDeclared]; an invalid name fails with
// [ErrInvalidName], and a name provided twice, a client's or an embedder's, fails startup; every failure names the
// client. Nothing is built until something injects it. anns are applied after its own; one that tags or converts the
// result fails startup.
func ProvideClient(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return provideNamed(name, constructor, anns, func(p Params, reg registry) (*Client, error) {
		return newClient(p, buildMode{registry: reg})
	})
}

// ProvideStreamClient provides a stream-only client as [ProvideClient] does: its [Client.Complete] fails with
// [ErrStreamOnly], and its provider skips the checks that guard non-streaming calls.
func ProvideStreamClient(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return provideNamed(name, constructor, anns, func(p Params, reg registry) (*Client, error) {
		p.StreamOnly = true

		return newClient(p, buildMode{registry: reg})
	})
}

// provideNamed provides what newFn builds under [NameTag](name), from the [Spec] constructor returns, checked whole,
// the provider registry and an http/httpclient client of the same name built from the Spec's HTTP config and
// settings. build chooses the provider.
func provideNamed[T any](
	name string,
	constructor any,
	anns []fx.Annotation,
	newFn func(Params, registry) (T, error),
) fx.Option {
	// Checked here as well as by Instance, so an invalid name fails once, before httpclient checks it too.
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	built := wiring.NameTag("spec::built", name)

	return fx.Options(
		wiring.Instance(name, constructor, checkSpec,
			fxwiring.SpecAnnotations(anns...),
			fxwiring.ResultTags(built),
		),
		httpclient.ProvideClient(name, httpSpec, fx.ParamTags(built)),
		wiring.Module(fx.Provide(fx.Annotate(
			func(
				spec Spec,
				reg registry,
				hc *http.Client,
				tp trace.TracerProvider,
				mp metric.MeterProvider,
				rec Recorder,
				logger *slog.Logger,
			) (T, error) {
				return newFn(Params{
					Name:           name,
					Spec:           spec,
					HTTPClient:     hc,
					TracerProvider: tp,
					MeterProvider:  mp,
					Recorder:       rec,
					Logger:         logger,
				}, reg)
			},
			fx.ParamTags(
				built,
				"",
				httpclient.NameTag(name),
				`optional:"true"`,
				`optional:"true"`,
				`optional:"true"`,
				`optional:"true"`,
			),
			fx.ResultTags(NameTag(name)),
		))),
	)
}

// checkSpec returns spec once it's checked whole, since the httpclient client is built from it first and checks only
// its own part.
func checkSpec(name string, spec Spec) (Spec, error) {
	if err := spec.validate(); err != nil {
		return Spec{}, fmt.Errorf("validating spec of client %q: %w", name, err)
	}

	return spec, nil
}

// SupportsLogprobs reports whether the client's model returns token log probabilities.
func (c *Client) SupportsLogprobs() bool {
	return c.model.Capabilities().Logprobs
}

// SupportsTemperature reports whether the client's model takes a sampling temperature.
func (c *Client) SupportsTemperature() bool {
	return c.model.Capabilities().Temperature
}

// Complete sends one call, bounded by the client's timeout, and returns its answer. It fails before sending with
// [ErrStreamOnly] on a stream-only client, [ErrEmptyFinalMessage] for no messages or an empty last message,
// [ErrUnsupportedSetting] for a field the model's capabilities lack, images on an assistant turn or a schema name
// outside OpenAI's pattern, or [ErrInvalidRequest] wrapping the schema's shaping error or a tool's parameters that
// can't be encoded. A refusal of the answer returns [ErrContentFiltered] beside
// a [Response] carrying the usage, and a refusal of the prompt itself, such as OpenAI's 400 with code content_filter,
// returns it with zero usage. Every call that reaches the provider is recorded.
func (c *Client) Complete(ctx context.Context, req Request) (Response, error) {
	return c.complete(ctx, req, 1, nil)
}

// complete is [Client.Complete] as one attempt of a [Client.Structured] call, recorded under attempt. judge, when set,
// checks an answer the model gave, and its error is recorded as the attempt's and returned.
func (c *Client) complete(ctx context.Context, req Request, attempt int, judge func(Response) error) (Response, error) {
	if c.streamOnly {
		return Response{}, classify(ErrStreamOnly)
	}

	req, err := c.prepare(req)
	if err != nil {
		return Response{}, invalidRequest(err)
	}

	if err = c.pace(ctx); err != nil {
		return Response{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	ctx, end := c.begin(ctx, operationChat)

	resp, err := c.model.Complete(ctx, req)
	returned := time.Now()

	if err == nil && judge != nil {
		err = judge(resp)
	}

	// Before recording, so the recorder and the span see the error the caller does.
	err = classify(err)

	end(outcome{
		attempt:      attempt,
		usage:        resp.Usage,
		stop:         resp.Stop,
		finishReason: resp.FinishReason,
		model:        resp.Model,
		err:          err,
		returned:     returned,
	})

	return resp, err
}

// Stream sends one streamed call, hands each piece of answer text to onDelta in order, and returns how it ended with
// the usage. The client's timeout doesn't apply. It fails before sending as Complete does, stream-only aside, and with
// [ErrUnsupportedSetting] for a request carrying tools or logprobs, which a [StreamResult] can't return. A refusal
// returns [ErrContentFiltered] beside the usage that arrived, and an error from onDelta stops reading and is returned
// as onDelta returned it, without a fault category. A stream that ends with no error and no report of how the answer
// stopped returns [ErrStreamIncomplete] beside the usage and model that arrived: the pieces already handed over may be
// only part of the answer.
func (c *Client) Stream(ctx context.Context, req Request, onDelta func(string) error) (StreamResult, error) {
	// A [StreamResult] carries text alone, so tool calls and logprobs would be dropped.
	if len(req.Tools) > 0 {
		return StreamResult{}, classify(fmt.Errorf("%w: tools in a streamed request", ErrUnsupportedSetting))
	}

	if req.Logprobs {
		return StreamResult{}, classify(fmt.Errorf("%w: logprobs in a streamed request", ErrUnsupportedSetting))
	}

	req, err := c.prepare(req)
	if err != nil {
		return StreamResult{}, invalidRequest(err)
	}

	if err = c.pace(ctx); err != nil {
		return StreamResult{}, err
	}

	ctx, end := c.begin(ctx, operationChat)

	result, err := c.model.Stream(ctx, req, markCallback(onDelta))
	// A response cut short but ended cleanly gives the provider no error: only a reported stop shows a whole answer.
	if err == nil && result.Stop == "" && result.FinishReason == "" {
		err = ErrStreamIncomplete
	}

	err = classifyStream(err)

	end(outcome{
		attempt:      1,
		usage:        result.Usage,
		stop:         result.Stop,
		finishReason: result.FinishReason,
		model:        result.Model,
		err:          err,
	})

	return result, err
}

// prepare checks req against the model, encodes its tools' parameters and replaces its schema with the wire form.
// Nothing has been sent when it fails, so its callers return every error it gives as an invalid request.
func (c *Client) prepare(req Request) (Request, error) {
	if n := len(req.Messages); n == 0 || req.Messages[n-1].empty() {
		return Request{}, ErrEmptyFinalMessage
	}

	for _, msg := range req.Messages {
		if msg.Role == RoleAssistant && len(msg.Images) > 0 {
			return Request{}, fmt.Errorf("%w: images on an assistant turn", ErrUnsupportedSetting)
		}
	}

	var err error

	if req.Tools, err = encodeTools(req.Tools); err != nil {
		return Request{}, err
	}

	caps := c.model.Capabilities()

	if req.Logprobs && !caps.Logprobs {
		return Request{}, fmt.Errorf("%w: logprobs on provider %s", ErrUnsupportedSetting, c.provider)
	}

	if req.Temperature != nil && !caps.Temperature {
		return Request{}, fmt.Errorf("%w: temperature on provider %s", ErrUnsupportedSetting, c.provider)
	}

	if req.Schema != nil {
		if err = checkSchemaName(req.Schema.Name); err != nil {
			return Request{}, err
		}

		shaped := &Schema{Name: req.Schema.Name}

		if shaped.Schema, err = c.model.Wire(req.Schema.Schema); err != nil {
			return Request{}, fmt.Errorf("shaping schema %s for provider %s: %w", req.Schema.Name, c.provider, err)
		}

		req.Schema = shaped
	}

	return req, nil
}
