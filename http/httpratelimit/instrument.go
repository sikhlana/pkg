package httpratelimit

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
)

// instrumentationName is the scope of the module's meter.
const instrumentationName = "go.saifmahmud.name/pkg/http/httpratelimit"

// The attributes of a decision: the limiter's name and the outcome.
const (
	limiterKey = attribute.Key("limiter")
	outcomeKey = attribute.Key("outcome")
)

// outcome is how a limiter decided a request.
type outcome string

// The outcomes of a decision.
const (
	outcomeAllowed   outcome = "allowed"
	outcomeLimited   outcome = "limited"
	outcomeContended outcome = "contended"
	outcomeUnlimited outcome = "unlimited"
	outcomeError     outcome = "error"
)

// instruments counts decisions. Built from no meter provider, it counts nothing and never reads OpenTelemetry's
// globals.
type instruments struct {
	decisions metric.Int64Counter
}

// newInstruments returns the instruments, an absent meter provider replaced by a no-op.
func newInstruments(mp metric.MeterProvider) (*instruments, error) {
	if mp == nil {
		mp = metricnoop.NewMeterProvider()
	}

	decisions, err := mp.Meter(instrumentationName).Int64Counter(
		"httpratelimit.decisions",
		metric.WithDescription("Number of rate limit decisions, by limiter and outcome."),
		metric.WithUnit("{decision}"),
	)
	if err != nil {
		return nil, fmt.Errorf("creating metric instruments: %w", err)
	}

	return &instruments{decisions: decisions}, nil
}

// counter counts one limiter's decisions, with an attribute set per outcome built once, so counting allocates
// nothing per request.
type counter struct {
	decisions metric.Int64Counter
	options   map[outcome]metric.AddOption
}

// forLimiter returns the counter of the limiter named name.
func (i *instruments) forLimiter(name string) counter {
	outcomes := []outcome{outcomeAllowed, outcomeLimited, outcomeContended, outcomeUnlimited, outcomeError}
	options := make(map[outcome]metric.AddOption, len(outcomes))

	for _, o := range outcomes {
		options[o] = metric.WithAttributeSet(attribute.NewSet(limiterKey.String(name), outcomeKey.String(string(o))))
	}

	return counter{decisions: i.decisions, options: options}
}

// count counts one decision that ended with o.
func (c counter) count(ctx context.Context, o outcome) {
	c.decisions.Add(ctx, 1, c.options[o])
}
