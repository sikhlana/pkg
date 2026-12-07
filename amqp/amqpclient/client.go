package amqpclient

import (
	"context"
	"errors"
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/wagslane/go-rabbitmq"
	"go.uber.org/fx"
)

// NameTag returns the fx name tag ProvideClient provides the connection name under, for injecting it with
// fx.ParamTags or a name struct tag.
func NameTag(name string) string {
	return fmt.Sprintf(`name:"amqpclient:client:%s"`, name)
}

// builtConfig names a ProvideClient constructor's result inside the private module that builds the connection from it.
const builtConfig = `name:"amqpclient:config::built"`

// ProvideClient provides the connection name under NameTag(name), built through the Provider with WithName(name) from
// the Config constructor returns, so the broker lists it under name. constructor can take any parameters fx can
// supply, and returns a Config, optionally followed by an error. Nothing is built, and no file is read, until
// something injects the connection. It connects as it's built, before the app starts, so an unreachable broker or
// rejected credentials fail building the app, and building can block for up to the number of addresses times
// connect_timeout, outside fx's start timeout. The app closes the connection when it stops, bounded by the stop
// context; its users must not close it. Every failure names the client. A name provided twice fails startup, and an
// invalid one with ErrInvalidName. anns are applied after its own; one that tags or converts the result fails startup.
func ProvideClient(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := checkName(name); err != nil {
		return fx.Error(err)
	}

	return fx.Module(
		"amqpclient",
		fx.Provide(
			fx.Private,
			fx.Annotate(constructor, append([]fx.Annotation{fx.ResultTags(builtConfig)}, anns...)...),
		),
		fx.Provide(fx.Annotate(
			func(cfg Config, p Provider, lc fx.Lifecycle) (*rabbitmq.Conn, error) {
				conn, err := p(cfg, WithName(name))
				if err != nil {
					return nil, fmt.Errorf("building client %q: %w", name, err)
				}

				c := &client{name: name, conn: conn}
				lc.Append(fx.Hook{OnStop: c.stop})

				return conn, nil
			},
			fx.ParamTags(builtConfig),
			fx.ResultTags(NameTag(name)),
		)),
	)
}

// client is a named connection's lifecycle.
type client struct {
	name string
	conn *rabbitmq.Conn
}

// stop closes the connection, which stops its reconnects. go-rabbitmq's Close waits for a connect in progress, which
// can take connect_timeout per address, and on a half-open connection for a close-ok that never comes, until
// heartbeats time out after about three heartbeat intervals. So stop gives up when ctx is done first, leaving the close
// to finish in the background. A connection already dropped closes with amqp.ErrClosed, which counts as closed.
func (c *client) stop(ctx context.Context) error {
	closed := make(chan error, 1)

	go func() {
		closed <- c.conn.Close()
	}()

	select {
	case err := <-closed:
		if err != nil && !errors.Is(err, amqp.ErrClosed) {
			return fmt.Errorf("closing client %q: %w", c.name, err)
		}

		return nil
	case <-ctx.Done():
		return fmt.Errorf("closing client %q: %w", c.name, ctx.Err())
	}
}
