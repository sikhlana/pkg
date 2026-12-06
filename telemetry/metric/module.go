package metric

import (
	otelmetric "go.opentelemetry.io/otel/metric"
	"go.uber.org/fx"
)

// Module provides the app's otelmetric.MeterProvider, built by New. It needs telemetry.Module and a *slog.Logger in
// the app.
var Module = fx.Module("telemetry/metric", fx.Provide(New))

// AsMeterProvider annotates v, a meter provider or a constructor returning one of any concrete type, as the provider
// New returns unchanged in place of building one. The app owns its lifecycle. Wrap it in fx.Supply or fx.Provide.
func AsMeterProvider(v any) any {
	return fx.Annotate(
		v,
		fx.As(new(otelmetric.MeterProvider)),
		fx.ResultTags(`name:"telemetry/metric:provider::supplied"`),
	)
}

// WithMeterProvider supplies mp as the provider New returns unchanged in place of building one. The app owns its
// lifecycle.
func WithMeterProvider(mp otelmetric.MeterProvider) fx.Option {
	return fx.Supply(AsMeterProvider(mp))
}
