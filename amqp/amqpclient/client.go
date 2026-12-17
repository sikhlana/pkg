package amqpclient

import (
	"context"
	"errors"
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/wagslane/go-rabbitmq"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// NameTag returns the fx name tag ProvideClient provides the connection name under, for injecting it with
// fx.ParamTags or a name struct tag.
func NameTag(name string) string {
	return wiring.NameTag("client", name)
}

// ProvideClient provides the connection name under NameTag(name), built through the Provider with WithName(name) from
// the [Spec] constructor returns, so the broker lists it under name. constructor can take any parameters fx can
// supply, and returns a Spec, optionally followed by an error; one returning anything else, the Config alone included,
// fails startup with ErrInvalidBuild, naming the client. Nothing is built, and no file is read, until something
// injects the connection. It connects as it's built, before the app starts, so an unreachable broker or rejected
// credentials fail building the app, and building can block for up to the number of addresses times the connect
// timeout, outside fx's start timeout. The app closes the connection when it stops, bounded by the stop context; its
// users must not close it. Every failure names the client. A name provided twice fails startup, and an invalid one
// with ErrInvalidName. anns are applied to constructor after its own; one that tags or converts the result fails
// startup.
func ProvideClient(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return wiring.Instance(name, constructor, newClient,
		fxwiring.SpecAnnotations(anns...),
		fxwiring.ResultTags(NameTag(name)))
}

// clientParams is newClient's input from the graph.
type clientParams struct {
	fx.In

	Provider  Provider
	Lifecycle fx.Lifecycle
}

// newClient builds the connection name from spec through the Provider and hooks its close into the lifecycle.
func newClient(name string, spec Spec, p clientParams) (*rabbitmq.Conn, error) {
	conn, err := p.Provider(spec, WithName(name))
	if err != nil {
		return nil, fmt.Errorf("building client %q: %w", name, err)
	}

	c := &client{name: name, conn: conn}
	p.Lifecycle.Append(fx.Hook{OnStop: c.stop})

	return conn, nil
}

// client is a named connection's lifecycle.
type client struct {
	name string
	conn *rabbitmq.Conn
}

// stop closes the connection, which stops its reconnects. go-rabbitmq's Close waits for a connect in progress, which
// can take the connect timeout per address, and on a half-open connection for a close-ok that never comes, until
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
