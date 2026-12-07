package redisclient

import (
	"context"
	"errors"
	"fmt"

	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.uber.org/fx"
)

// NameTag returns the fx name tag ProvideClient provides the client name under, for injecting it with fx.ParamTags or
// a name struct tag.
func NameTag(name string) string {
	return fmt.Sprintf(`name:"redisclient:client:%s"`, name)
}

// builtConfig names a ProvideClient constructor's result inside the private module that builds the client from it.
const builtConfig = `name:"redisclient:config::built"`

// ProvideClient provides the client name under NameTag(name), built through the Provider with WithName(name) from
// the Config constructor returns. constructor can take any parameters fx can supply, and returns a Config, optionally
// followed by an error. Nothing is built, and no file is read, until something injects the client. The app pings the
// client when it starts, so an unreachable server or rejected credentials fail startup, and closes it when it stops.
// With a metric.MeterProvider in the graph, the client records each command's duration and reports its pool from the
// moment it's built, so a cluster node created by a constructor that uses it before start is reported too, until it's
// closed. Every failure names the client. A name provided twice fails startup, and an invalid one
// with ErrInvalidName. anns are applied after its own; one that tags or converts the result fails startup.
func ProvideClient(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := checkName(name); err != nil {
		return fx.Error(err)
	}

	return fx.Module(
		"redisclient",
		fx.Provide(
			fx.Private,
			fx.Annotate(constructor, append([]fx.Annotation{fx.ResultTags(builtConfig)}, anns...)...),
		),
		fx.Provide(fx.Annotate(
			func(
				cfg Config,
				p Provider,
				lc fx.Lifecycle,
				_ loggerInstall,
				mp metric.MeterProvider,
			) (redis.UniversalClient, error) {
				rdb, err := p(cfg, WithName(name))
				if err != nil {
					return nil, fmt.Errorf("building client %q: %w", name, err)
				}

				c := &client{name: name, rdb: rdb}

				err = c.instrument(mp)
				if err != nil {
					return nil, err
				}

				lc.Append(fx.Hook{OnStart: c.start, OnStop: c.stop})

				return rdb, nil
			},
			fx.ParamTags(builtConfig, "", "", `optional:"true"`, `optional:"true"`),
			fx.ResultTags(NameTag(name)),
		)),
	)
}

// client is a named client's lifecycle.
type client struct {
	name string
	rdb  redis.UniversalClient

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

// start pings the client. fx runs no OnStop for a hook whose OnStart failed, so a failure unregisters the metrics and
// closes the client before it's returned, stopping its pool's dialers.
func (c *client) start(ctx context.Context) error {
	if err := c.rdb.Ping(ctx).Err(); err != nil {
		if c.unregister != nil {
			close(c.unregister)
		}

		return errors.Join(fmt.Errorf("pinging client %q: %w", c.name, err), c.rdb.Close())
	}

	return nil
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
