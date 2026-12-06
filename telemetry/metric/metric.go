// Package metric provides the app's OpenTelemetry meter provider, exporting metrics over OTLP with telemetry's shared
// settings, or the provider the app supplies. Without an endpoint, the provider records and exports nothing. The
// export interval and timeout come from OTEL_METRIC_EXPORT_INTERVAL and OTEL_METRIC_EXPORT_TIMEOUT, which the SDK
// reads.
package metric

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	otelmetric "go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/telemetry"
)

// Params holds New's inputs. With fx, Logger comes from the app, Resource from telemetry.Module, and the rest are
// optional.
type Params struct {
	fx.In

	Lifecycle fx.Lifecycle
	Logger    *slog.Logger
	Resource  *resource.Resource

	// ErrorSink orders New's stop hook before the sink is uninstalled, so errors from the final export are logged.
	ErrorSink telemetry.ErrorSink

	Telemetry telemetry.Config `optional:"true"`

	// Exporter builds the metric exporter. Without one, metrics go over OTLP HTTP.
	Exporter Exporter `name:"telemetry/metric:exporter::wired" optional:"true"`

	// Supplied replaces the provider New would build. New returns it unchanged and never shuts it down.
	Supplied otelmetric.MeterProvider `name:"telemetry/metric:provider::supplied" optional:"true"`
}

// New returns the app's meter provider. With Supplied, it returns that, logging a warning when
// OTEL_EXPORTER_OTLP_METRICS_ENDPOINT, OTEL_METRIC_EXPORT_INTERVAL or OTEL_METRIC_EXPORT_TIMEOUT is set too. Otherwise,
// when Telemetry doesn't enable metrics, it returns a noop provider. Otherwise it builds the exporter and returns an
// SDK provider with Resource that aggregates from the first measurement. Before start nothing is exported, nothing
// connects and New starts no goroutine. A gRPC exporter's client holds idle goroutines from when it's built, which end
// on stop. On start, a periodic export begins at the environment's interval, and measurements recorded before then go
// out with the first export. On stop, it collects and exports once more within the stop hook's deadline and shuts the
// exporter down. A failed export or shutdown is logged at Warn, never returned. Metrics go out only on the export
// interval and on stop: the returned provider's ForceFlush doesn't export.
//
// New fails with telemetry.Config.Enabled's errors for a bad OTEL_METRICS_EXPORTER or endpoint variable, with
// telemetry.ErrUnsupportedProtocol when the environment's protocol isn't one Exporter speaks, and with the exporter's
// build error, such as a TLS file it can't read, so those fail building the app rather than starting it.
func New(p Params) (otelmetric.MeterProvider, error) {
	if p.Supplied != nil {
		warnUnused(p.Logger)

		return p.Supplied, nil
	}

	enabled, enabledErr := p.Telemetry.Enabled("METRICS")
	if enabledErr != nil {
		return nil, enabledErr
	}

	if !enabled {
		return noop.NewMeterProvider(), nil
	}

	exporter := p.Exporter

	if exporter.Provider == nil {
		exporter = httpExporter
	}

	if err := telemetry.CheckProtocol("METRICS", exporter.Protocols); err != nil {
		return nil, err
	}

	// The OTLP exporters neither read the context nor connect while they're built.
	metrics, buildErr := exporter.Provider(context.Background(), p.Telemetry, p.Logger)
	if buildErr != nil {
		return nil, fmt.Errorf("building metric exporter: %w", buildErr)
	}

	// A reader is attached only when the provider is built, and a ManualReader runs nothing until it's collected from,
	// so the app's provider gets one now and the periodic export reads it through a bridge from start to stop.
	reader := sdkmetric.NewManualReader(
		sdkmetric.WithTemporalitySelector(metrics.Temporality),
		sdkmetric.WithAggregationSelector(metrics.Aggregation),
	)

	mp := sdkmetric.NewMeterProvider(sdkmetric.WithResource(p.Resource), sdkmetric.WithReader(reader))

	var exporting *sdkmetric.MeterProvider

	p.Lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			// A PeriodicReader starts exporting as soon as it's built, and collects only once a provider registers it.
			// No instrument is created on this provider, so it exports only what the bridge produces, under the same
			// resource.
			exporting = sdkmetric.NewMeterProvider(
				sdkmetric.WithResource(p.Resource),
				sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metrics, sdkmetric.WithProducer(bridge{reader}))),
			)

			return nil
		},
		OnStop: func(ctx context.Context) error {
			if err := exporting.Shutdown(ctx); err != nil {
				p.Logger.LogAttrs(ctx, slog.LevelWarn, "shutting down the metric export failed", slog.Any("error", err))
			}

			if err := mp.Shutdown(ctx); err != nil {
				p.Logger.LogAttrs(
					ctx,
					slog.LevelWarn,
					"shutting down the meter provider failed",
					slog.Any("error", err),
				)
			}

			return nil
		},
	})

	return mp, nil
}

// bridge produces what the app's provider aggregated, for the periodic reader to export. Each Produce collects once,
// so delta temporality resets once per export.
type bridge struct {
	reader *sdkmetric.ManualReader
}

// Produce collects from the app's provider and returns its scope metrics.
func (b bridge) Produce(ctx context.Context) ([]metricdata.ScopeMetrics, error) {
	var rm metricdata.ResourceMetrics

	if err := b.reader.Collect(ctx, &rm); err != nil {
		return nil, fmt.Errorf("collecting metrics: %w", err)
	}

	return rm.ScopeMetrics, nil
}

// warnUnused logs a warning naming the settings a supplied provider leaves unused, counting only settings no other
// signal reads: OTEL_EXPORTER_OTLP_METRICS_ENDPOINT, OTEL_METRIC_EXPORT_INTERVAL and OTEL_METRIC_EXPORT_TIMEOUT. The
// shared Config's endpoint and OTEL_EXPORTER_OTLP_ENDPOINT don't count, since other signals export through them.
func warnUnused(logger *slog.Logger) {
	var unused []string

	for _, name := range []string{
		"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT",
		"OTEL_METRIC_EXPORT_INTERVAL",
		"OTEL_METRIC_EXPORT_TIMEOUT",
	} {
		if os.Getenv(name) != "" {
			unused = append(unused, name)
		}
	}

	if len(unused) > 0 {
		logger.Warn("telemetry settings are unused, since the app supplied a meter provider",
			slog.String("unused", strings.Join(unused, ", ")))
	}
}
