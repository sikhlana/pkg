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

// mode is the name Module registers the connector under.
const mode = "redis"

// Params is New's input.
type Params struct {
	fx.In

	// Config is the connector's section. It's validated when a half opens, never when the connector is built.
	Config Config

	// Provider builds each half's client from Config.Client when the half opens.
	Provider redisclient.Provider
}

// Connector is the redis broadcast connector. Building it connects to nothing and reads no file: each half validates
// the whole Config and builds its own client from Config.Client when it opens, and closes it when it closes, so the
// halves open and close independently and always reach the same Redis.
type Connector struct {
	cfg      Config
	provider redisclient.Provider
}

// publisher is the redis connector's publish half.
type publisher struct {
	cfg    Config
	client redis.UniversalClient
}

// subscription is the redis connector's subscribe half.
type subscription struct {
	client redis.UniversalClient
	pubsub *redis.PubSub
}

// New returns a Connector over p.
func New(p Params) *Connector {
	return &Connector{cfg: p.Config, provider: p.Provider}
}

// OpenPublisher validates the Config and builds the publishing client, named broadcast-publish.
func (c *Connector) OpenPublisher(context.Context) (broadcast.Publisher, error) {
	client, err := c.client("broadcast-publish")
	if err != nil {
		return nil, err
	}

	return &publisher{cfg: c.cfg, client: client}, nil
}

// OpenSubscriber validates the Config, builds the subscribing client, named broadcast-subscribe, and subscribes to one
// channel per topic, returning once Redis has confirmed every subscription. It subscribes to no pattern, so a topic
// this replica doesn't subscribe to never reaches its connection.
func (c *Connector) OpenSubscriber(ctx context.Context, topics []string) (broadcast.Subscription, error) {
	client, err := c.client("broadcast-subscribe")
	if err != nil {
		return nil, err
	}

	channels := make([]string, 0, len(topics))

	for _, t := range topics {
		channels = append(channels, c.cfg.channel(t))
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

// client validates the Config and builds a client named name.
func (c *Connector) client(name string) (redis.UniversalClient, error) {
	if err := validate(c.cfg); err != nil {
		return nil, fmt.Errorf("validating config: %w", err)
	}

	client, err := c.provider(c.cfg.Client, redisclient.WithName(name))
	if err != nil {
		return nil, fmt.Errorf("building client: %w", err)
	}

	return client, nil
}

// Publish publishes frame on topic's channel. It returns when ctx's deadline passes, as every command on the client
// does.
func (p *publisher) Publish(ctx context.Context, topic string, frame []byte) error {
	if err := p.client.Publish(ctx, p.cfg.channel(topic), frame).Err(); err != nil {
		return fmt.Errorf("publishing: %w", err)
	}

	return nil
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
