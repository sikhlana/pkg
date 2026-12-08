package amqpqueue

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/queue"
)

// mode is the name Module registers the connector under.
const mode = "amqp"

// Params is New's input.
type Params struct {
	fx.In

	// Config is the connector's section. It's validated when a half opens, never when the connector is built.
	Config Config

	// Provider builds each half's connection from Config.Client when the half opens.
	Provider amqpclient.Provider

	// Logger receives go-rabbitmq's lines and the connector's own: a retry delay capped at the longest tier. Nil, or
	// none in the graph, discards them.
	Logger *slog.Logger `optional:"true"`
}

// Connector is the amqp queue connector. Building it connects to nothing: each half validates the whole Config and
// builds its own connection from Config.Client when it opens, named queue-send and queue-receive, so a publishing
// connection the broker blocks never stalls acknowledgements. Every settlement but an acknowledgement republishes
// through the send half, so a receiving half opens only while the send half is open.
type Connector struct {
	cfg      Config
	provider amqpclient.Provider
	logger   *slog.Logger

	// margin is added to the worker's hold on a message for each consumer's timeout. Tests lower it.
	margin time.Duration

	mu     sync.Mutex
	sender *sender
}

// New returns a Connector over p.
func New(p Params) *Connector {
	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Connector{cfg: p.Config, provider: p.Provider, logger: logger, margin: defaultConsumerTimeoutMargin}
}

// OpenSender validates the Config, builds the queue-send connection and a publisher in confirm mode on it.
func (c *Connector) OpenSender(context.Context) (queue.SendCloser, error) {
	if err := validate(c.cfg); err != nil {
		return nil, fmt.Errorf("validating config: %w", err)
	}

	s, err := newSender(c.provider, c.cfg.Client, c.logger)
	if err != nil {
		return nil, err
	}

	s.closed = func() {
		c.mu.Lock()
		defer c.mu.Unlock()

		if c.sender == s {
			c.sender = nil
		}
	}

	c.mu.Lock()
	c.sender = s
	c.mu.Unlock()

	return s, nil
}

// OpenReceiver validates the Config, builds the queue-receive connection and starts a consumer on the queue name that
// declares nothing, with opts.Concurrency workers and prefetch and a consumer timeout of opts.HandlerTimeout plus a
// minute, returning once it consumes. It fails with ErrSendNotOpen while the send half isn't open, and with the
// broker's error, naming the queue, when the queue doesn't exist.
func (c *Connector) OpenReceiver(ctx context.Context, name string, opts queue.ReceiveOptions) (queue.Receiver, error) {
	if err := validate(c.cfg); err != nil {
		return nil, fmt.Errorf("validating config: %w", err)
	}

	c.mu.Lock()
	s := c.sender
	c.mu.Unlock()

	if s == nil {
		return nil, ErrSendNotOpen
	}

	return newReceiver(ctx, receiverParams{
		provider: c.provider,
		cfg:      c.cfg,
		name:     name,
		opts:     opts,
		margin:   c.margin,
		sender:   s,
		logger:   c.logger,
	})
}
