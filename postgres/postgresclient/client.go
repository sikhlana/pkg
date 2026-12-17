package postgresclient

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// NameTag returns the fx name tag ProvideClient provides the pool name under, for injecting it with fx.ParamTags or a
// name struct tag.
func NameTag(name string) string {
	return wiring.NameTag("client", name)
}

// meterName is the instrumentation scope of the pool metrics a named pool reports.
const meterName = "go.saifmahmud.name/pkg/postgres/postgresclient"

// ProvideClient provides the pool name under NameTag(name), built through the Provider with WithName(name) from the
// [Spec] constructor returns. constructor can take any parameters fx can supply, and returns a Spec, optionally
// followed by an error; one returning anything else, the Config alone included, fails startup with ErrInvalidBuild,
// naming the pool. Nothing is built, and no file is read, until something injects the pool. The app pings the pool
// when it starts, so an unreachable server or rejected credentials fail startup, and closes it when it stops. With a
// metric.MeterProvider in the graph, the pool reports its connections from start until it's closed. Every failure
// names the pool. A name provided twice fails startup, and an invalid one with ErrInvalidName. anns are applied to
// constructor after its own; one that tags or converts the result fails startup.
func ProvideClient(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return wiring.Instance(name, constructor, newClient,
		fxwiring.SpecAnnotations(anns...),
		fxwiring.ResultTags(NameTag(name)))
}

// clientParams is newClient's input from the graph.
type clientParams struct {
	fx.In

	Provider      Provider
	Lifecycle     fx.Lifecycle
	MeterProvider metric.MeterProvider `optional:"true"`
}

// newClient builds the pool name from spec through the Provider and hooks it into the lifecycle.
func newClient(name string, spec Spec, p clientParams) (*pgxpool.Pool, error) {
	pool, err := p.Provider(spec, WithName(name))
	if err != nil {
		return nil, fmt.Errorf("building client %q: %w", name, err)
	}

	c := &client{name: name, pool: pool, mp: p.MeterProvider}
	p.Lifecycle.Append(fx.Hook{OnStart: c.start, OnStop: c.stop})

	return pool, nil
}

// client is a named pool's lifecycle.
type client struct {
	name string
	pool *pgxpool.Pool
	mp   metric.MeterProvider
	reg  metric.Registration
}

// start pings the pool, then registers its pool metrics when there's a meter provider. fx runs no OnStop for a hook
// whose OnStart failed, so a failure closes the pool before it's returned, stopping its health check and dialers.
func (c *client) start(ctx context.Context) error {
	if err := c.pool.Ping(ctx); err != nil {
		c.pool.Close()

		return fmt.Errorf("pinging client %q: %w", c.name, err)
	}

	if c.mp == nil {
		return nil
	}

	reg, err := registerPoolMetrics(c.mp, c.pool, c.name)
	if err != nil {
		c.pool.Close()

		return fmt.Errorf("registering pool metrics of client %q: %w", c.name, err)
	}

	c.reg = reg

	return nil
}

// stop unregisters the pool metrics and closes the pool. pgxpool's Close waits for every acquired connection to be
// released, so stop gives up when ctx is done first, leaving the close to finish in the background.
func (c *client) stop(ctx context.Context) error {
	var unregErr error

	if c.reg != nil {
		if err := c.reg.Unregister(); err != nil {
			unregErr = fmt.Errorf("unregistering pool metrics of client %q: %w", c.name, err)
		}
	}

	closed := make(chan struct{})

	go func() {
		c.pool.Close()
		close(closed)
	}()

	select {
	case <-closed:
		return unregErr
	case <-ctx.Done():
		return errors.Join(unregErr, fmt.Errorf("closing client %q: %w", c.name, ctx.Err()))
	}
}

// registerPoolMetrics reports pool's statistics through mp, under otelpgx's instrument names, until the returned
// registration is unregistered. otelpgx's own RecordStats can't be unregistered, and its callback would keep a closed
// pool alive.
func registerPoolMetrics(mp metric.MeterProvider, pool *pgxpool.Pool, name string) (metric.Registration, error) {
	meter := mp.Meter(meterName)

	acquired, errAcquired := meter.Int64ObservableUpDownCounter("pgxpool.acquired_connections",
		metric.WithDescription("Number of currently acquired connections in the pool."))
	idle, errIdle := meter.Int64ObservableUpDownCounter("pgxpool.idle_connections",
		metric.WithDescription("Number of currently idle connections in the pool."))
	total, errTotal := meter.Int64ObservableUpDownCounter("pgxpool.total_connections",
		metric.WithDescription("Total number of connections in the pool, constructing, acquired and idle."))
	maxConns, errMax := meter.Int64ObservableGauge("pgxpool.max_connections",
		metric.WithDescription("Maximum size of the pool."))
	waits, errWaits := meter.Int64ObservableCounter("pgxpool.empty_acquire",
		metric.WithDescription("Cumulative count of acquires that waited because the pool was empty."))
	waitTime, errWaitTime := meter.Int64ObservableCounter("pgxpool.empty_acquire_wait_time",
		metric.WithDescription("Total time acquires waited because the pool was empty."), metric.WithUnit("ns"))

	if err := errors.Join(errAcquired, errIdle, errTotal, errMax, errWaits, errWaitTime); err != nil {
		return nil, err
	}

	attrs := metric.WithAttributeSet(attribute.NewSet(
		semconv.DBSystemNamePostgreSQL,
		semconv.DBClientConnectionPoolName(name),
	))

	return meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		s := pool.Stat()

		o.ObserveInt64(acquired, int64(s.AcquiredConns()), attrs)
		o.ObserveInt64(idle, int64(s.IdleConns()), attrs)
		o.ObserveInt64(total, int64(s.TotalConns()), attrs)
		o.ObserveInt64(maxConns, int64(s.MaxConns()), attrs)
		o.ObserveInt64(waits, s.EmptyAcquireCount(), attrs)
		o.ObserveInt64(waitTime, s.EmptyAcquireWaitTime().Nanoseconds(), attrs)

		return nil
	}, acquired, idle, total, maxConns, waits, waitTime)
}
