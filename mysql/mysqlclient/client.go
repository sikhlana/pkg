package mysqlclient

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/XSAM/otelsql"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.uber.org/fx"
)

// NameTag returns the fx name tag ProvideClient provides the pool name under, for injecting it with fx.ParamTags or a
// name struct tag.
func NameTag(name string) string {
	return fmt.Sprintf(`name:"mysqlclient:client:%s"`, name)
}

// builtConfig names a ProvideClient constructor's result inside the private module that builds the pool from it.
const builtConfig = `name:"mysqlclient:config::built"`

// ProvideClient provides the pool name under NameTag(name), built through the Provider with WithName(name) from the
// Config constructor returns. constructor can take any parameters fx can supply, and returns a Config, optionally
// followed by an error. Nothing is built, and no file is read, until something injects the pool. The app pings the pool
// when it starts, so an unreachable server or rejected credentials fail startup, and closes it when it stops. With a
// metric.MeterProvider in the graph, the pool reports its connections from start until it's closed. Every failure
// names the pool. A name provided twice fails startup, and an invalid one with ErrInvalidName. anns are applied after
// its own; one that tags or converts the result fails startup.
func ProvideClient(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := checkName(name); err != nil {
		return fx.Error(err)
	}

	return fx.Module(
		"mysqlclient",
		fx.Provide(
			fx.Private,
			fx.Annotate(constructor, append([]fx.Annotation{fx.ResultTags(builtConfig)}, anns...)...),
		),
		fx.Provide(fx.Annotate(
			func(cfg Config, p Provider, lc fx.Lifecycle, mp metric.MeterProvider) (*sql.DB, error) {
				db, err := p(cfg, WithName(name))
				if err != nil {
					return nil, fmt.Errorf("building client %q: %w", name, err)
				}

				c := &client{name: name, db: db, mp: mp}
				lc.Append(fx.Hook{OnStart: c.start, OnStop: c.stop})

				return db, nil
			},
			fx.ParamTags(builtConfig, "", "", `optional:"true"`),
			fx.ResultTags(NameTag(name)),
		)),
	)
}

// client is a named pool's lifecycle.
type client struct {
	name string
	db   *sql.DB
	mp   metric.MeterProvider
	reg  metric.Registration
}

// start pings the pool, then registers its pool metrics when there's a meter provider. fx runs no OnStop for a hook
// whose OnStart failed, so a failure closes the pool before it's returned, stopping its connection opener.
func (c *client) start(ctx context.Context) error {
	if err := c.db.PingContext(ctx); err != nil {
		return errors.Join(fmt.Errorf("pinging client %q: %w", c.name, err), c.db.Close())
	}

	if c.mp == nil {
		return nil
	}

	reg, err := otelsql.RegisterDBStatsMetrics(c.db,
		otelsql.WithMeterProvider(c.mp),
		otelsql.WithAttributes(semconv.DBSystemNameMySQL, semconv.DBClientConnectionPoolName(c.name)),
	)
	if err != nil {
		return errors.Join(fmt.Errorf("registering pool metrics of client %q: %w", c.name, err), c.db.Close())
	}

	c.reg = reg

	return nil
}

// stop unregisters the pool metrics and closes the pool. database/sql's Close doesn't wait for a query in progress, so
// stop never outlasts its context.
func (c *client) stop(context.Context) error {
	var unregErr error

	if c.reg != nil {
		if err := c.reg.Unregister(); err != nil {
			unregErr = fmt.Errorf("unregistering pool metrics of client %q: %w", c.name, err)
		}
	}

	var closeErr error

	if err := c.db.Close(); err != nil {
		closeErr = fmt.Errorf("closing client %q: %w", c.name, err)
	}

	return errors.Join(unregErr, closeErr)
}
