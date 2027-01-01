package httpclient

import (
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// Provider builds a client from a [Spec]. The Spec is checked, every problem with its Config and its Settings reported
// together as one configvalidator.Errors, the Config's under their config keys and the Settings' under their field
// paths, such as Settings.Timeout. With TLS enabled the CA and key pair, and with a file-backed proxy URL that file,
// are read once, then re-read as they rotate, at most once per Settings.ReloadInterval. Material that can't be loaded,
// and an invalid proxy URL, fail the build. A Config that names a dialer makes every connection go through it, within
// Settings.DialTimeout; one the app doesn't have is among the Config's problems. The client's transport is cloned from
// http.DefaultTransport, so it negotiates HTTP/2 over TLS, with the Spec applied over it; it never reads the
// environment's proxy variables, and has no middleware. opts set per-build settings, such as [WithName], and a nil
// Option is skipped.
type Provider func(spec Spec, opts ...Option) (*http.Client, error)

// ProviderParams is NewProvider's input.
type ProviderParams struct {
	fx.In

	// Logger receives the clients' records: tlsconfig's and the proxy URL's, when they're loaded and rotate. Nil, or
	// none in the graph, discards them.
	Logger *slog.Logger `optional:"true"`

	// Dialers are the app's dialers, one of which a Spec's Config may name. Nil, or none in the graph, is an app with
	// none, where a Config that names one fails the build.
	Dialers *dialer.Dialers `optional:"true"`

	// TracerProvider, MeterProvider and Propagator instrument every client the Provider builds when any is set: its
	// transport is wrapped, inside any middleware, so each round trip, a retry or a redirect hop among them, gets a
	// client span and the HTTP client metrics, and carries the trace context. Each one absent is a no-op, never
	// OpenTelemetry's global. With none set, clients aren't instrumented.
	TracerProvider trace.TracerProvider          `optional:"true"`
	MeterProvider  metric.MeterProvider          `optional:"true"`
	Propagator     propagation.TextMapPropagator `optional:"true"`
}

// NewProvider returns a Provider whose clients log through p.Logger and are instrumented through p's providers.
func NewProvider(p ProviderParams) Provider {
	instr := newInstrumentation(p.TracerProvider, p.MeterProvider, p.Propagator)
	base := p.Logger

	if base == nil {
		base = slog.New(slog.DiscardHandler)
	}

	return func(spec Spec, opts ...Option) (*http.Client, error) {
		o := buildOptions(opts)
		logger := base

		if o.name != "" {
			logger = logger.With(slog.String("client", o.name))
		}

		d, err := spec.validate(p.Dialers)
		if err != nil {
			return nil, fmt.Errorf("validating spec: %w", err)
		}

		cfg, s := spec.Config, spec.Settings

		tlsConfig, err := cfg.TLS.TLSConfig(logger, tlsconfig.WithReloadInterval(s.ReloadInterval))
		if err != nil {
			return nil, fmt.Errorf("building tls config: %w", err)
		}

		rt, err := withProxy(transport(s, tlsConfig, d), cfg.Proxy, logger, s.ReloadInterval)
		if err != nil {
			return nil, fmt.Errorf("building proxy: %w", err)
		}

		return &http.Client{
			Transport: instr.wrap(rt, cfg.External),
			Timeout:   s.timeout(),
		}, nil
	}
}

// transport returns baseTransport with s applied over it, dialling through d unless it's nil. Proxy is always cleared,
// so the clone's http.ProxyFromEnvironment never survives.
func transport(s Settings, tlsConfig *tls.Config, d *dialer.Dialer) *http.Transport {
	t := baseTransport()

	t.DialContext = (&net.Dialer{Timeout: s.dialTimeout(), KeepAlive: s.keepAlive()}).DialContext

	if d != nil {
		t.DialContext = (&timedDialer{dialer: d, timeout: s.dialTimeout()}).DialContext
	}

	t.TLSHandshakeTimeout = s.tlsHandshakeTimeout()
	t.ResponseHeaderTimeout = s.ResponseHeaderTimeout
	t.IdleConnTimeout = s.idleConnTimeout()
	t.TLSClientConfig = tlsConfig
	t.Proxy = nil

	// Zero keeps net/http's default, which for MaxIdleConns isn't the "no limit" a zero on the field would mean.
	if s.MaxIdleConns > 0 {
		t.MaxIdleConns = s.MaxIdleConns
	}

	if s.MaxIdleConnsPerHost > 0 {
		t.MaxIdleConnsPerHost = s.MaxIdleConnsPerHost
	}

	if s.MaxConnsPerHost > 0 {
		t.MaxConnsPerHost = s.MaxConnsPerHost
	}

	return t
}

// baseTransport returns a clone of http.DefaultTransport, which keeps ForceAttemptHTTP2, without which a custom dialer
// or TLS configuration drops to HTTP/1.1. When something has replaced http.DefaultTransport with another round tripper,
// as HTTP mocking libraries do, it returns a transport with net/http's default settings instead.
func baseTransport() *http.Transport {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		return t.Clone()
	}

	return &http.Transport{
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       DefaultIdleConnTimeout,
		TLSHandshakeTimeout:   DefaultTLSHandshakeTimeout,
		ExpectContinueTimeout: time.Second,
	}
}
