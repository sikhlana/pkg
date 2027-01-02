package amqpqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/queue"
)

// mode is the name Module registers the backend under.
const mode = "amqp"

// Params is New's input from the graph, beside the Settings.
type Params struct {
	fx.In

	// Config is the backend's section. It's validated when a half opens, never when the backend is built.
	Config Config

	// Provider builds each half's connection from Config.Client, at amqpclient's default developer settings, when the
	// half opens.
	Provider amqpclient.Provider

	// Logger receives go-rabbitmq's lines and the backend's own: a retry delay capped at the longest tier. Nil, or
	// none in the graph, discards them.
	Logger *slog.Logger `optional:"true"`
}

// Backend is the amqp queue backend. Building it connects to nothing: each half validates the whole Config and
// builds its own connection from Config.Client when it opens, at amqpclient's default developer settings, named
// queue-send and queue-receive, so a publishing connection the broker blocks never stalls acknowledgements. Every
// settlement but an acknowledgement republishes through the send half, so a receiving half opens only while the send
// half is open.
type Backend struct {
	cfg      Config
	tiers    []time.Duration
	provider amqpclient.Provider
	logger   *slog.Logger

	// margin is added to twice the worker's hold on a message for each consumer's timeout. Tests lower it.
	margin time.Duration

	mu     sync.Mutex
	sender *sender
}

// New returns a Backend over p.Config, retrying on s's tiers, connecting through p.Provider. It checks s, failing with
// [ErrInvalidRetryTier] under the field path of each invalid tier, such as Settings.RetryTiers[1], but validates
// p.Config only when a half opens.
func New(s Settings, p Params) (*Backend, error) {
	if err := s.check(); err != nil {
		return nil, fmt.Errorf("validating settings: %w", err)
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Backend{
		cfg:      p.Config,
		tiers:    s.tiers(),
		provider: p.Provider,
		logger:   logger,
		margin:   defaultConsumerTimeoutMargin,
	}, nil
}

// OpenSender validates the Config, builds the queue-send connection and a publisher in confirm mode on it.
func (b *Backend) OpenSender(context.Context) (queue.SendCloser, error) {
	if err := b.cfg.validateSection(); err != nil {
		return nil, fmt.Errorf("validating config: %w", err)
	}

	s, err := newSender(b.provider, b.cfg.Client, b.logger)
	if err != nil {
		return nil, err
	}

	s.closed = func() {
		b.mu.Lock()
		defer b.mu.Unlock()

		if b.sender == s {
			b.sender = nil
		}
	}

	b.mu.Lock()
	b.sender = s
	b.mu.Unlock()

	return s, nil
}

// closeHalf runs closing, which closes a half's connection last, and returns its error, or ctx's when ctx ends first,
// leaving it to finish in the background. go-rabbitmq's closes take no context. They wait for a write the broker isn't
// reading, for the dial of a reconnect, and on a half-open connection for a reply that never comes. A connection
// already gone counts as closed.
func closeHalf(ctx context.Context, closing func() error) error {
	done := make(chan error, 1)

	go func() { done <- closing() }()

	var err error

	select {
	case err = <-done:
	case <-ctx.Done():
		err = ctx.Err()
	}

	if err == nil || errors.Is(err, amqp.ErrClosed) {
		return nil
	}

	return fmt.Errorf("closing connection: %w", err)
}

// OpenReceiver validates the Config, builds the queue-receive connection and starts a consumer on the queue name that
// declares nothing, with opts.Concurrency workers and prefetch and a consumer timeout of twice opts.HandlerTimeout plus
// a minute, returning once it consumes. It fails with ErrSendNotOpen while the send half isn't open, and with the
// broker's error, naming the queue, when the queue doesn't exist.
func (b *Backend) OpenReceiver(ctx context.Context, name string, opts queue.ReceiveOptions) (queue.Receiver, error) {
	if err := b.cfg.validateSection(); err != nil {
		return nil, fmt.Errorf("validating config: %w", err)
	}

	b.mu.Lock()
	s := b.sender
	b.mu.Unlock()

	if s == nil {
		return nil, ErrSendNotOpen
	}

	return newReceiver(ctx, receiverParams{
		provider: b.provider,
		client:   b.cfg.Client,
		tiers:    b.tiers,
		name:     name,
		opts:     opts,
		margin:   b.margin,
		sender:   s,
		logger:   b.logger,
	})
}
