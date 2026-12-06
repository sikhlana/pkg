// Package otlpgrpc exports telemetry/metric's metrics over OTLP gRPC instead of HTTP, so only the apps that import it
// build gRPC.
package otlpgrpc

import (
	"context"
	"fmt"
	"log/slog"

	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.uber.org/fx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"go.saifmahmud.name/pkg/telemetry"
	"go.saifmahmud.name/pkg/telemetry/metric"
)

// New is the metric.ExporterProvider for OTLP over gRPC. An endpoint from the Config is dialled at its host and port,
// ignoring any path; its scheme picks plaintext (http) or TLS (https). It connects lazily, so an unreachable collector
// doesn't fail it.
func New(ctx context.Context, cfg telemetry.Config, logger *slog.Logger) (sdkmetric.Exporter, error) {
	var opts []otlpmetricgrpc.Option

	if cfg.Endpoint != "" {
		opts = append(opts, otlpmetricgrpc.WithEndpointURL(cfg.Endpoint))
	}

	if len(cfg.Headers) > 0 {
		opts = append(opts, otlpmetricgrpc.WithHeaders(cfg.Headers))
	}

	switch {
	case cfg.UseTLS():
		tlsCfg, err := cfg.TLS.TLSConfig(logger)
		if err != nil {
			return nil, fmt.Errorf("building tls config: %w", err)
		}

		opts = append(opts, otlpmetricgrpc.WithTLSCredentials(credentials.NewTLS(tlsCfg)))
	case cfg.Plaintext():
		// TLS settings from the environment become credentials that beat the http scheme's plaintext, and only a dial
		// option, applied after the exporter's own, overrides them.
		opts = append(opts, otlpmetricgrpc.WithDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())))
	}

	exporter, err := otlpmetricgrpc.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("building otlp grpc exporter: %w", err)
	}

	return exporter, nil
}

// ProvideExporter wires New as metric.Module's exporter, speaking telemetry.ProtocolGRPC.
func ProvideExporter() fx.Option {
	return metric.WithExporter(metric.Exporter{Provider: New, Protocols: []string{telemetry.ProtocolGRPC}})
}
