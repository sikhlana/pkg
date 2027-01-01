package redisclient

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// NameTag returns the fx name tag ProvideClient provides the client name under, for injecting it with fx.ParamTags or
// a name struct tag.
func NameTag(name string) string {
	return wiring.NameTag("client", name)
}

// ProvideClient provides the client name under NameTag(name), built through the Provider with WithName(name) from
// the [Spec] constructor returns. constructor can take any parameters fx can supply, and returns a Spec, optionally
// followed by an error; one returning anything else, the Config alone included, fails startup with ErrInvalidBuild,
// naming the client. Nothing is built, and no file is read, until something injects the client. The app pings the
// client when it starts, so an unreachable server or rejected credentials fail startup, and closes it when it stops.
// The ping ends half a second before the app's time to start is up, or a tenth of what's left when that's less, so that
// a server that never answers fails startup with an error that names the client and the last dial that failed.
// With a metric.MeterProvider in the graph, the client records each command's duration and reports its pool from the
// moment it's built, so a cluster node created by a constructor that uses it before start is reported too, until it's
// closed. Every failure names the client. A name provided twice fails startup, and an invalid one with
// ErrInvalidName. anns are applied to constructor after its own; one that tags or converts the result fails startup.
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
	LoggerInstall loggerInstall        `optional:"true"`
	MeterProvider metric.MeterProvider `optional:"true"`
}

// newClient builds the client name from spec through the Provider, instruments it and hooks it into the lifecycle.
func newClient(name string, spec Spec, p clientParams) (redis.UniversalClient, error) {
	rdb, err := p.Provider(spec, WithName(name))
	if err != nil {
		return nil, fmt.Errorf("building client %q: %w", name, err)
	}

	c := &client{name: name, rdb: rdb}

	c.dials.watch(rdb)

	err = c.instrument(p.MeterProvider)
	if err != nil {
		return nil, err
	}

	p.Lifecycle.Append(fx.StartStopHook(c.start, c.stop))

	return rdb, nil
}

// client is a named client's lifecycle.
type client struct {
	name  string
	rdb   redis.UniversalClient
	dials lastDial

	// unregister, closed on stop or a failed start, unregisters the pool metrics redisotel registered. It's nil when
	// there's no meter provider.
	unregister chan struct{}
}

// instrument attaches the client's per-command and pool metrics when there's a meter provider. It runs as the client
// is built, before anything in the graph can use it: redisotel instruments a cluster's nodes as they're created, so
// a node an injecting constructor creates before start is reported too. A failure closes the client.
func (c *client) instrument(mp metric.MeterProvider) error {
	if mp == nil {
		return nil
	}

	c.unregister = make(chan struct{})

	err := redisotel.InstrumentMetrics(c.rdb,
		redisotel.WithMeterProvider(mp),
		redisotel.WithPoolName(c.name),
		redisotel.WithAttributes(semconv.DBClientConnectionPoolName(c.name)),
		redisotel.WithCloseChan(c.unregister),
	)
	if err != nil {
		close(c.unregister)

		return errors.Join(fmt.Errorf("instrumenting metrics of client %q: %w", c.name, err), c.rdb.Close())
	}

	return nil
}

// reportTime is the most a ping leaves of the app's time to start, for its failure to be returned in.
const reportTime = 500 * time.Millisecond

// pingContext returns the context a client pings with as the app starts within ctx. It ends a little before ctx does,
// by reportTime or a tenth of what's left, whichever is less: once ctx has ended, fx returns its error in place of the
// hook's, which is the one that names the client.
func pingContext(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, bounded := ctx.Deadline()

	if !bounded {
		return context.WithCancel(ctx)
	}

	return context.WithDeadline(ctx, deadline.Add(-min(reportTime, time.Until(deadline)/10)))
}

// start pings the client. fx runs no OnStop for a hook whose OnStart failed, so a failure unregisters the metrics and
// closes the client before it's returned, stopping its pool's dialers.
func (c *client) start(ctx context.Context) error {
	pingCtx, cancel := pingContext(ctx)
	defer cancel()

	err := c.rdb.Ping(pingCtx).Err()
	if err == nil {
		return nil
	}

	if dialErr := c.dials.failure(); dialErr != nil && !errors.Is(err, dialErr) {
		err = fmt.Errorf("%w: last dial: %w", err, dialErr)
	}

	if c.unregister != nil {
		close(c.unregister)
	}

	return errors.Join(fmt.Errorf("pinging client %q: %w", c.name, err), c.rdb.Close())
}

// stop unregisters the pool metrics and closes the client.
func (c *client) stop(context.Context) error {
	if c.unregister != nil {
		close(c.unregister)
	}

	if err := c.rdb.Close(); err != nil && !errors.Is(err, redis.ErrClosed) {
		return fmt.Errorf("closing client %q: %w", c.name, err)
	}

	return nil
}
