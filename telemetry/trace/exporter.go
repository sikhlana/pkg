package trace

import (
	"context"
	"fmt"
	"log/slog"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/telemetry"
)

// The OTLP protocols, as OTEL_EXPORTER_OTLP_PROTOCOL names them. Each is the telemetry package's constant of the same
// name.
const (
	// ProtocolHTTPProtobuf is OTLP over HTTP with protobuf payloads, the HTTP exporter's default.
	ProtocolHTTPProtobuf = telemetry.ProtocolHTTPProtobuf

	// ProtocolHTTPJSON is OTLP over HTTP with JSON payloads.
	ProtocolHTTPJSON = telemetry.ProtocolHTTPJSON

	// ProtocolGRPC is OTLP over gRPC.
	ProtocolGRPC = telemetry.ProtocolGRPC
)

// ExporterProvider builds the span exporter from the operator's shared Config. A field that's set is passed to the
// exporter as an option; an empty one is left for the exporter to read from the environment. TLS settings are used
// only when cfg.UseTLS reports so, through cfg.TLSConfig, and log through logger.
type ExporterProvider func(ctx context.Context, cfg telemetry.Config, logger *slog.Logger) (
	sdktrace.SpanExporter, error)

// Exporter pairs an ExporterProvider with the OTLP protocols its exporters speak, which the environment's protocol
// is checked against.
type Exporter struct {
	Provider  ExporterProvider
	Protocols []string
}

// httpExporter is the exporter New builds when the app wires none.
var httpExporter = Exporter{Provider: NewHTTPExporter, Protocols: []string{ProtocolHTTPProtobuf, ProtocolHTTPJSON}}

// NewHTTPExporter is the ExporterProvider for OTLP over HTTP. An endpoint from the Config has /v1/traces appended, as
// OTEL_EXPORTER_OTLP_ENDPOINT does. The payload is JSON when the environment's protocol, as [telemetry.Protocol] reads
// it, is http/json, and protobuf otherwise.
func NewHTTPExporter(ctx context.Context, cfg telemetry.Config, logger *slog.Logger) (sdktrace.SpanExporter, error) {
	var opts []otlptracehttp.Option

	if cfg.Endpoint != "" {
		endpoint, err := cfg.EndpointURL("v1/traces")
		if err != nil {
			return nil, err
		}

		opts = append(opts, otlptracehttp.WithEndpointURL(endpoint))
	}

	if len(cfg.Headers) > 0 {
		opts = append(opts, otlptracehttp.WithHeaders(cfg.Headers))
	}

	switch {
	case cfg.UseTLS():
		tlsCfg, err := cfg.TLSConfig(logger)
		if err != nil {
			return nil, fmt.Errorf("building tls config: %w", err)
		}

		opts = append(opts, otlptracehttp.WithTLSClientConfig(tlsCfg))
	case cfg.Plaintext():
		// The SDK would otherwise refuse to start with TLS settings from the environment beside an http endpoint.
		opts = append(opts, otlptracehttp.WithTLSClientConfig(nil))
	}

	// The SDK would take HTTP/JSON, in any case but lower, for protobuf.
	if telemetry.Protocol("TRACES") == ProtocolHTTPJSON {
		opts = append(opts, otlptracehttp.WithEncoding(otlptracehttp.EncodingJSON))
	}

	exporter, err := otlptracehttp.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("building otlp http exporter: %w", err)
	}

	return exporter, nil
}

// AsExporter annotates v, an Exporter or a constructor returning one, as the exporter New builds spans' exporter
// with. Wrap it in fx.Supply or fx.Provide.
func AsExporter(v any) any {
	return fx.Annotate(v, fx.ResultTags(`name:"telemetry/trace:exporter::wired"`))
}

// WithExporter supplies the exporter New builds spans' exporter with, in place of OTLP over HTTP.
func WithExporter(exporter Exporter) fx.Option {
	return fx.Supply(AsExporter(exporter))
}
