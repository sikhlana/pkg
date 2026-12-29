// Package trace provides the app's OpenTelemetry tracer provider, exporting spans over OTLP with telemetry's shared
// settings, or the provider the app supplies. Without an endpoint, the provider records and exports nothing. The
// sampler comes from OTEL_TRACES_SAMPLER and OTEL_TRACES_SAMPLER_ARG, which the SDK reads.
package trace

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"strconv"
	"strings"

	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	oteltrace "go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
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

	// ErrorSink orders New's stop hook before the sink is uninstalled, so errors from the final flush are logged.
	ErrorSink telemetry.ErrorSink

	Telemetry telemetry.Config `optional:"true"`

	// Exporter builds the span exporter. Without one, spans go over OTLP HTTP.
	Exporter Exporter `name:"telemetry/trace:exporter::wired" optional:"true"`

	// Supplied replaces the provider New would build. New returns it unchanged and never shuts it down.
	Supplied oteltrace.TracerProvider `name:"telemetry/trace:provider::supplied" optional:"true"`
}

// New returns the app's tracer provider. With Supplied, it returns that. Otherwise, when Telemetry doesn't enable
// traces, it returns a noop provider that carries an incoming span context forward and exports nothing. Otherwise it
// returns an SDK provider with Resource, sampling as OTEL_TRACES_SAMPLER and OTEL_TRACES_SAMPLER_ARG say: on start it
// builds the span exporter and attaches it through a batch span processor, and on stop it shuts the provider down,
// flushing buffered spans under [telemetry.FlushContext], so a collector that never answers doesn't make stopping fail.
// Spans ended before start are dropped, and nothing runs in the background before start. A failed export or shutdown is
// logged at Warn, never returned.
//
// New fails with [telemetry.Config.Enabled]'s errors for a bad OTEL_TRACES_EXPORTER or endpoint variable, with
// [ErrUnsupportedProtocol] when the environment's protocol isn't one [Exporter] speaks, and with [ErrInvalidSampler]
// or [ErrInvalidSamplerArg] for a sampler variable the SDK would replace with a default. The sampler variables are checked
// only when New builds the provider. Building the exporter, which reads the TLS files, fails start.
func New(p Params) (oteltrace.TracerProvider, error) {
	if p.Supplied != nil {
		return p.Supplied, nil
	}

	enabled, enabledErr := p.Telemetry.Enabled("TRACES")
	if enabledErr != nil {
		return nil, enabledErr
	}

	if !enabled {
		return noop.NewTracerProvider(), nil
	}

	exporter := p.Exporter

	if exporter.Provider == nil {
		exporter = httpExporter
	}

	if err := telemetry.CheckProtocol("TRACES", exporter.Protocols); err != nil {
		return nil, err
	}

	if err := checkSampler(); err != nil {
		return nil, err
	}

	tp := sdktrace.NewTracerProvider(sdktrace.WithResource(p.Resource))

	p.Lifecycle.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			spans, err := exporter.Provider(ctx, p.Telemetry, p.Logger)
			if err != nil {
				return fmt.Errorf("building span exporter: %w", err)
			}

			tp.RegisterSpanProcessor(sdktrace.NewBatchSpanProcessor(spans))

			return nil
		},
		OnStop: func(ctx context.Context) error {
			flushCtx, cancel := telemetry.FlushContext(ctx)
			defer cancel()

			if err := tp.Shutdown(flushCtx); err != nil {
				p.Logger.LogAttrs(
					ctx,
					slog.LevelWarn,
					"shutting down the tracer provider failed",
					slog.Any("error", err),
				)
			}

			return nil
		},
	})

	return tp, nil
}

// checkSampler fails with [ErrInvalidSampler] when OTEL_TRACES_SAMPLER names no sampler the SDK knows, and with
// [ErrInvalidSamplerArg] when OTEL_TRACES_SAMPLER_ARG beside a ratio sampler isn't a ratio from 0 to 1. It reads both as
// the SDK does, which would otherwise fall back to a default; see docs/telemetry.md, "Config over the environment".
func checkSampler() error {
	const samplerVar, argVar = "OTEL_TRACES_SAMPLER", "OTEL_TRACES_SAMPLER_ARG"

	sampler := strings.TrimSpace(os.Getenv(samplerVar))

	switch strings.ToLower(sampler) {
	case "", "always_on", "always_off", "parentbased_always_on", "parentbased_always_off":
		return nil
	case "traceidratio", "parentbased_traceidratio":
	default:
		return fmt.Errorf("%w: %s is %q", ErrInvalidSampler, samplerVar, sampler)
	}

	arg := strings.TrimSpace(os.Getenv(argVar))

	if arg == "" {
		return nil
	}

	// The SDK accepts NaN, which passes both of its range checks.
	if r, err := strconv.ParseFloat(arg, 64); err != nil || math.IsNaN(r) || r < 0 || r > 1 {
		return fmt.Errorf("%w: %s is %q", ErrInvalidSamplerArg, argVar, arg)
	}

	return nil
}

// AsTracerProvider annotates v, a tracer provider or a constructor returning one of any concrete type, as the provider
// New returns unchanged in place of building one. The app owns its lifecycle. Wrap it in fx.Supply or fx.Provide.
func AsTracerProvider(v any) any {
	return fx.Annotate(
		v,
		fx.As(new(oteltrace.TracerProvider)),
		fx.ResultTags(`name:"telemetry/trace:provider::supplied"`),
	)
}

// WithTracerProvider supplies tp as the provider New returns unchanged in place of building one. The app owns its
// lifecycle.
func WithTracerProvider(tp oteltrace.TracerProvider) fx.Option {
	return fx.Supply(AsTracerProvider(tp))
}
