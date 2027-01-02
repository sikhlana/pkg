package redisbroadcast

import (
	"context"
	"errors"
	"fmt"

	"github.com/redis/go-redis/v9"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

// mode is the name Module registers the backend under.
const mode = "redis"

// Params is New's input.
type Params struct {
	fx.In

	// Config is the backend's section. It's validated when a half opens, never when the backend is built.
	Config Config

	// Provider builds each half's client from Config.Client, at redisclient's default developer settings, when the half
	// opens.
	Provider redisclient.Provider
}

// Backend is the redis broadcast backend. Building it connects to nothing and reads no file: each half validates
// the whole Config and builds its own client from Config.Client, at redisclient's default developer settings, when it
// opens, and closes it when it closes, so the halves open and close independently and always reach the same Redis.
type Backend struct {
	cfg      Config
	provider redisclient.Provider
}

// publisher is the redis backend's publish half.
type publisher struct {
	cfg    Config
	client redis.UniversalClient
}

// subscription is the redis backend's subscribe half.
type subscription struct {
	client redis.UniversalClient
	pubsub *redis.PubSub
}

// New returns a Backend over p.
func New(p Params) *Backend {
	return &Backend{cfg: p.Config, provider: p.Provider}
}

// OpenPublisher validates the Config and builds the publishing client, named broadcast-publish.
func (b *Backend) OpenPublisher(context.Context) (broadcast.Publisher, error) {
	client, err := b.client("broadcast-publish")
	if err != nil {
		return nil, err
	}

	return &publisher{cfg: b.cfg, client: client}, nil
}

// OpenSubscriber validates the Config, builds the subscribing client, named broadcast-subscribe, and subscribes to one
// channel per topic, returning once Redis has confirmed every subscription. It subscribes to no pattern, so a topic
// this replica doesn't subscribe to never reaches its connection.
func (b *Backend) OpenSubscriber(ctx context.Context, topics []string) (broadcast.Subscription, error) {
	client, err := b.client("broadcast-subscribe")
	if err != nil {
		return nil, err
	}

	channels := make([]string, 0, len(topics))

	for _, t := range topics {
		channels = append(channels, b.cfg.channel(t))
	}

	pubsub := client.Subscribe(ctx, channels...)

	for range channels {
		msg, recvErr := pubsub.Receive(ctx)
		if recvErr != nil {
			return nil, errors.Join(fmt.Errorf("subscribing: %w", recvErr), pubsub.Close(), client.Close())
		}

		if _, ok := msg.(*redis.Subscription); !ok {
			return nil, errors.Join(
				fmt.Errorf("subscribing: unexpected reply %T", msg),
				pubsub.Close(),
				client.Close(),
			)
		}
	}

	return &subscription{client: client, pubsub: pubsub}, nil
}

// client validates the Config and builds a client named name, at redisclient's default developer settings.
func (b *Backend) client(name string) (redis.UniversalClient, error) {
	if err := b.cfg.validateSection(); err != nil {
		return nil, fmt.Errorf("validating config: %w", err)
	}

	client, err := b.provider(redisclient.Spec{Config: b.cfg.Client}, redisclient.WithName(name))
	if err != nil {
		return nil, fmt.Errorf("building client: %w", err)
	}

	return client, nil
}

// Publish publishes frame on topic's channel, once: when the connection fails before Redis answers it returns the
// error, though Redis may have published the frame. Once ctx ends, by deadline or cancellation, it returns an error
// matching ctx's, even while Redis doesn't answer. go-redis bounds a command by its context's deadline alone, so it runs
// on its own goroutine while Publish waits for it or for ctx; a command that completed as ctx ended reports its own
// result. A command abandoned this way ends when Redis answers or Close closes the client, and may still publish the
// frame; meanwhile it holds one of the client's pooled connections and may still read frame, so the caller mustn't
// reuse frame. With every pooled connection held, a further publish waits for one until its own ctx ends. A ctx that
// can't end publishes on the caller's goroutine.
func (p *publisher) Publish(ctx context.Context, topic string, frame []byte) error {
	if ctx.Done() == nil {
		return publishResult(ctx, p.send(ctx, topic, frame))
	}

	done := make(chan error, 1)

	go func() { done <- p.send(ctx, topic, frame) }()

	select {
	case err := <-done:
		return publishResult(ctx, err)
	case <-ctx.Done():
		select {
		case err := <-done:
			return publishResult(ctx, err)
		default:
			return fmt.Errorf("publishing: %w", ctx.Err())
		}
	}
}

// send sends frame's PUBLISH to Redis at most once.
func (p *publisher) send(ctx context.Context, topic string, frame []byte) error {
	return p.client.Process(ctx, sentOnce{redis.NewIntCmd(ctx, "publish", p.cfg.channel(topic), frame)})
}

// sentOnce is a command go-redis doesn't send again when its reply is lost. go-redis retries any other command then,
// and a PUBLISH Redis had already run would reach every subscriber twice.
type sentOnce struct {
	*redis.IntCmd
}

// NoRetry returns true.
func (sentOnce) NoRetry() bool {
	return true
}

// publishResult wraps a completed PUBLISH's error, nil when Redis accepted the frame. When ctx has ended too, the error
// also wraps ctx's: a deadline ends the command's socket read and ctx together, and go-redis's i/o timeout doesn't wrap
// context.DeadlineExceeded.
func publishResult(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return fmt.Errorf("publishing: %w: %w", ctx.Err(), err)
	default:
		return fmt.Errorf("publishing: %w", err)
	}
}

// Close closes the publishing client.
func (p *publisher) Close(context.Context) error {
	return p.client.Close()
}

// Serve hands every message on the subscribed channels to deliver until ctx ends. When the connection drops, go-redis
// reconnects and resubscribes; messages published meanwhile are lost, never replayed.
func (s *subscription) Serve(ctx context.Context, deliver func(context.Context, []byte)) error {
	messages := s.pubsub.Channel()

	for {
		select {
		case <-ctx.Done():
			return nil
		case m, ok := <-messages:
			if !ok {
				return nil
			}

			deliver(ctx, []byte(m.Payload))
		}
	}
}

// Close closes the subscription and its client.
func (s *subscription) Close(context.Context) error {
	return errors.Join(s.pubsub.Close(), s.client.Close())
}
