package trace

import (
	"errors"

	"go.saifmahmud.name/pkg/telemetry"
)

var (
	// ErrInvalidSampler reports an OTEL_TRACES_SAMPLER other than always_on, always_off, traceidratio,
	// parentbased_always_on, parentbased_always_off and parentbased_traceidratio, compared trimmed and
	// case-insensitively.
	ErrInvalidSampler = errors.New("invalid sampler")

	// ErrInvalidSamplerArg reports an OTEL_TRACES_SAMPLER_ARG beside traceidratio or parentbased_traceidratio that
	// isn't a ratio from 0 to 1.
	ErrInvalidSamplerArg = errors.New("invalid sampler argument")
)

// ErrUnsupportedProtocol reports an OTEL_EXPORTER_OTLP_TRACES_PROTOCOL or OTEL_EXPORTER_OTLP_PROTOCOL naming a
// protocol the app's exporter doesn't speak. It's [telemetry.ErrUnsupportedProtocol], so [errors.Is] matches either
// name.
var ErrUnsupportedProtocol = telemetry.ErrUnsupportedProtocol
