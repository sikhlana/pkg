package telemetry

import (
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	oteltrace "go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
)

// Module provides the *resource.Resource and the propagation.TextMapPropagator the signals share, and the ErrorSink,
// which sends OpenTelemetry's own errors and log messages to the app's *slog.Logger while the app runs. It doesn't
// touch OpenTelemetry's global tracer provider, meter provider or propagator; list InstallGlobals for that. The signals
// read the operator's Config from the app themselves.
var Module = fx.Module("telemetry",
	fx.Provide(NewResource, NewPropagator, NewErrorSink),
	// Builds the ErrorSink, and so installs it, even in an app with no signal depending on it. Each signal's ErrorSink
	// Params field orders its stop hooks before the uninstall.
	fx.Invoke(func(ErrorSink) {}),
)

// InstallGlobals sets OpenTelemetry's global propagator to the app's and, when the app has them, its global tracer
// provider and meter provider, for third-party libraries that can only read the globals. It sets them when the app is
// built, so code that reads them in an invoke sees them. It never restores what it replaced. The globals are
// process-wide: list InstallGlobals in an app, not in tests that build several apps.
var InstallGlobals = fx.Invoke(func(p globalsParams) {
	otel.SetTextMapPropagator(p.Propagator) //nolint:forbidigo // the one place that sets the globals

	if p.TracerProvider != nil {
		otel.SetTracerProvider(p.TracerProvider) //nolint:forbidigo // the one place that sets the globals
	}

	if p.MeterProvider != nil {
		otel.SetMeterProvider(p.MeterProvider) //nolint:forbidigo // the one place that sets the globals
	}
})

// globalsParams is InstallGlobals' input.
type globalsParams struct {
	fx.In

	Propagator     propagation.TextMapPropagator
	TracerProvider oteltrace.TracerProvider `optional:"true"`
	MeterProvider  metric.MeterProvider     `optional:"true"`
}
