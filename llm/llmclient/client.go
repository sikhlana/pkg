package llmclient

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"golang.org/x/time/rate"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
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
	return fmt.Sprintf(`name:"llmclient:client:%s"`, name)
}

// builtConfig names a constructor's [Config] inside the private module that builds a client or an embedder from it.
const builtConfig = `name:"llmclient:config::built"`

// Params is what [New] and [NewEmbedder] build from: every field a plain value a caller can fill in without fx.
type Params struct {
	// Name names the client in errors, records and telemetry. It's non-empty, with only letters, digits, "-", "_" and
	// ".".
	Name string

	// Config is the client's operator settings, validated by [New].
	Config Config

	// Provider builds the client's [Model] from [Config].
	Provider Provider

	// HTTPClient sends the provider's requests. The provider gets a copy with Timeout zero, since Config.Timeout bounds
	// calls and an HTTP timeout would cut every stream. Nil builds one from Config's HTTP section through httpclient,
	// named for the client and instrumented through TracerProvider and MeterProvider.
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

	// registry, set on the fx path, supplies the provider the Config names, looked up once the Config is validated.
	registry registry
}

// build validates p and builds its [Model], returning it beside the core that wraps it. The Config is validated here
// on both paths, standalone and fx, so a missing provider reports the same configvalidator error either way.
func build(p Params, mode buildMode) (*core, Model, error) {
	if err := checkName(p.Name); err != nil {
		return nil, nil, err
	}

	cfg := p.Config

	if err := configvalidator.Validate(&cfg); err != nil {
		return nil, nil, fmt.Errorf("validating config of client %q: %w", p.Name, err)
	}

	if mode.registry != nil {
		provider, err := mode.registry.lookup(cfg.Provider)
		if err != nil {
			return nil, nil, fmt.Errorf("building client %q: %w", p.Name, err)
		}

		p.Provider = provider
	}

	if p.Provider == nil {
		return nil, nil, fmt.Errorf("building client %q: %w: no provider given", p.Name, ErrUnknownProvider)
	}

	if cfg.HTTP.Timeout != 0 {
		return nil, nil, fmt.Errorf(
			"%w: http.timeout on client %q, whose timeout bounds calls",
			ErrUnsupportedSetting,
			p.Name,
		)
	}

	if mode.embedding && cfg.MaxOutputTokens != 0 {
		return nil, nil, fmt.Errorf("%w: max_output_tokens on embedder %q", ErrUnsupportedSetting, p.Name)
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	apiKey, err := openKey(cfg.APIKey, p.Name, logger)
	if err != nil {
		return nil, nil, fmt.Errorf("opening api key of client %q: %w", p.Name, err)
	}

	hc, err := httpClient(p, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("building the http client of client %q: %w", p.Name, err)
	}

	model, err := p.Provider(cfg, ProviderParams{
		HTTPClient: hc,
		APIKey:     apiKey,
		StreamOnly: p.StreamOnly,
		Embedding:  mode.embedding,
		Timeout:    cfg.timeout(),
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
		provider:  cfg.Provider,
		modelID:   cfg.Model,
		timeout:   cfg.timeout(),
		limiter:   newLimiter(cfg.RequestsPerMinute),
		recorder:  p.Recorder,
		telemetry: tel,
	}

	return c, model, nil
}

// httpClient returns a copy of p.HTTPClient with Timeout zero, or with none given, one built from cfg's HTTP section
// through httpclient's Provider under the client's name, instrumented through p's providers, so a client built without
// fx still takes its TLS, proxy and pool settings from config and never from the environment.
func httpClient(p Params, cfg Config) (*http.Client, error) {
	given := p.HTTPClient

	if given == nil {
		built, err := httpclient.NewProvider(httpclient.ProviderParams{
			Logger:         p.Logger,
			TracerProvider: p.TracerProvider,
			MeterProvider:  p.MeterProvider,
		})(cfg.HTTP, httpclient.WithName(p.Name))
		if err != nil {
			return nil, err
		}

		given = built
	}

	hc := *given
	hc.Timeout = 0

	return &hc, nil
}

// checkToolParameters returns [ErrUnsupportedSetting] unless t's parameters are a JSON object.
func checkToolParameters(t Tool) error {
	raw, err := t.ParametersJSON()
	if err != nil {
		return err
	}

	if raw.Kind() != '{' {
		return fmt.Errorf("%w: parameters of tool %s aren't a JSON object", ErrUnsupportedSetting, t.Name)
	}

	return nil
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

// New builds a client from p without fx, making no network call. It fails, naming the client, with [ErrInvalidName], a
// configvalidator error for a missing provider or model, [ErrUnsupportedSetting] for a nonzero http.timeout or a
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

// ProvideClient provides the client name under [NameTag](name), built with [New] from the [Config] constructor returns,
// through the provider its [Provider] field names. It composes [httpclient.ProvideClient](name, ...) from the
// [Config]'s HTTP section, so an app's [httpclient.ProvideMiddleware](name, ...) sees every request, and takes the
// graph's [*slog.Logger], [trace.TracerProvider], [metric.MeterProvider] and [Recorder] when it has them. constructor
// can take any parameters fx can supply, and returns a [Config], optionally followed by an error. A provider nobody
// registered fails startup with [ErrUnknownProvider], an invalid name with [ErrInvalidName], and a name provided twice
// through httpclient's own check; every failure names the client. anns are applied after its own; one that tags or
// converts the result fails startup.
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

// builtParams is httpConfig's input: the Config a client's or an embedder's constructor returned.
type builtParams struct {
	fx.In

	Config Config `name:"llmclient:config::built"`
}

// httpConfig returns the HTTP section of the Config p carries, for the composed httpclient client.
func httpConfig(p builtParams) httpclient.Config {
	return p.Config.HTTP
}

// provideNamed provides what newFn builds under [NameTag](name), from the [Config] constructor returns, the provider
// registry and an http/httpclient client of the same name. It validates nothing itself: build does, then looks the
// provider up.
func provideNamed[T any](
	name string,
	constructor any,
	anns []fx.Annotation,
	newFn func(Params, registry) (T, error),
) fx.Option {
	if err := checkName(name); err != nil {
		return fx.Error(err)
	}

	return fx.Module(
		"llmclient",
		fx.Provide(
			fx.Private,
			fx.Annotate(constructor, append([]fx.Annotation{fx.ResultTags(builtConfig)}, anns...)...),
		),
		httpclient.ProvideClient(name, httpConfig),
		fx.Provide(fx.Annotate(
			func(
				cfg Config,
				reg registry,
				hc *http.Client,
				tp trace.TracerProvider,
				mp metric.MeterProvider,
				rec Recorder,
				logger *slog.Logger,
			) (T, error) {
				return newFn(Params{
					Name:           name,
					Config:         cfg,
					HTTPClient:     hc,
					TracerProvider: tp,
					MeterProvider:  mp,
					Recorder:       rec,
					Logger:         logger,
				}, reg)
			},
			fx.ParamTags(
				builtConfig,
				"",
				httpclient.NameTag(name),
				`optional:"true"`,
				`optional:"true"`,
				`optional:"true"`,
				`optional:"true"`,
			),
			fx.ResultTags(NameTag(name)),
		)),
	)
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

// complete is [Client.Complete] as one attempt of a [Structured] call, recorded under attempt. judge, when set, checks
// an answer the model gave, and its error is recorded as the attempt's and returned.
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
// as onDelta returned it, without a fault category.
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

// prepare checks req against the model and replaces its schema with the wire form. Nothing has been sent when it
// fails, so its callers return every error it gives as an invalid request.
func (c *Client) prepare(req Request) (Request, error) {
	if n := len(req.Messages); n == 0 || req.Messages[n-1].empty() {
		return Request{}, ErrEmptyFinalMessage
	}

	for _, msg := range req.Messages {
		if msg.Role == RoleAssistant && len(msg.Images) > 0 {
			return Request{}, fmt.Errorf("%w: images on an assistant turn", ErrUnsupportedSetting)
		}
	}

	for _, t := range req.Tools {
		if err := checkToolParameters(t); err != nil {
			return Request{}, err
		}
	}

	caps := c.model.Capabilities()

	if req.Logprobs && !caps.Logprobs {
		return Request{}, fmt.Errorf("%w: logprobs on provider %s", ErrUnsupportedSetting, c.provider)
	}

	if req.Temperature != nil && !caps.Temperature {
		return Request{}, fmt.Errorf("%w: temperature on provider %s", ErrUnsupportedSetting, c.provider)
	}

	if req.Schema != nil {
		if err := checkSchemaName(req.Schema.Name); err != nil {
			return Request{}, err
		}

		wire, err := c.model.Wire(req.Schema.Schema)
		if err != nil {
			return Request{}, fmt.Errorf("shaping schema %s for provider %s: %w", req.Schema.Name, c.provider, err)
		}

		req.Schema = &Schema{Name: req.Schema.Name, Schema: wire}
	}

	return req, nil
}
