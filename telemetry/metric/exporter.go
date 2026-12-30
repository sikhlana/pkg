package metric

import (
	"context"
	"fmt"
	"log/slog"

	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/telemetry"
)

// ExporterProvider builds the metric exporter from the operator's shared Config. A field that's set is passed to the
// exporter as an option; an empty one is left for the exporter to read from the environment. TLS settings are used
// only when cfg.UseTLS reports so, through cfg.TLSConfig, and log through logger. The exporter must not connect until
// it first exports, since New builds it before the app starts.
type ExporterProvider func(ctx context.Context, cfg telemetry.Config, logger *slog.Logger) (sdkmetric.Exporter, error)

// Exporter pairs an ExporterProvider with the OTLP protocols its exporters speak, which the environment's protocol
// is checked against.
type Exporter struct {
	Provider  ExporterProvider
	Protocols []string
}

// httpExporter is the exporter New builds when the app wires none. OpenTelemetry's metric HTTP exporter sends only
// protobuf, so it doesn't claim http/json.
var httpExporter = Exporter{Provider: NewHTTPExporter, Protocols: []string{telemetry.ProtocolHTTPProtobuf}}

// NewHTTPExporter is the ExporterProvider for OTLP over HTTP with protobuf payloads. An endpoint from the Config has
// /v1/metrics appended, as OTEL_EXPORTER_OTLP_ENDPOINT does. Temporality is left to
// OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE, cumulative when it's unset.
func NewHTTPExporter(ctx context.Context, cfg telemetry.Config, logger *slog.Logger) (sdkmetric.Exporter, error) {
	var opts []otlpmetrichttp.Option

	if cfg.Endpoint != "" {
		endpoint, err := cfg.EndpointURL("v1/metrics")
		if err != nil {
			return nil, err
		}

		opts = append(opts, otlpmetrichttp.WithEndpointURL(endpoint))
	}

	if len(cfg.Headers) > 0 {
		opts = append(opts, otlpmetrichttp.WithHeaders(cfg.Headers))
	}

	switch {
	case cfg.UseTLS():
		tlsCfg, err := cfg.TLSConfig(logger)
		if err != nil {
			return nil, fmt.Errorf("building tls config: %w", err)
		}

		opts = append(opts, otlpmetrichttp.WithTLSClientConfig(tlsCfg))
	case cfg.Plaintext():
		// The SDK would otherwise refuse to start with TLS settings from the environment beside an http endpoint.
		opts = append(opts, otlpmetrichttp.WithTLSClientConfig(nil))
	}

	exporter, err := otlpmetrichttp.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("building otlp http exporter: %w", err)
	}

	return exporter, nil
}

// AsExporter annotates v, an Exporter or a constructor returning one, as the exporter New builds metrics' exporter
// with. Wrap it in fx.Supply or fx.Provide.
func AsExporter(v any) any {
	return fx.Annotate(v, fx.ResultTags(`name:"telemetry/metric:exporter::wired"`))
}

// WithExporter supplies the exporter New builds metrics' exporter with, in place of OTLP over HTTP.
func WithExporter(exporter Exporter) fx.Option {
	return fx.Supply(AsExporter(exporter))
}
