package broadcast

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/codec"
)

// reservedPrefix starts every topic the module keeps for its own use.
const reservedPrefix = "broadcast."

// Sender broadcasts values. *Broadcaster implements it; consumers inject Sender so a test can swap in a spy.
type Sender interface {
	// Broadcast sends v on topic to every replica, as Broadcaster.Broadcast does.
	Broadcast(ctx context.Context, topic string, v any) error
}

// BroadcasterParams is NewBroadcaster's input.
type BroadcasterParams struct {
	fx.In

	// Lifecycle opens the connector's publish half when the app starts and closes it when the app stops.
	Lifecycle fx.Lifecycle

	// Config names the connector's mode, which labels the broadcaster's spans and metrics.
	Config Config

	// Connector is the connector Config.Mode selects. Module selects it from the registered connectors.
	Connector Connector `name:"broadcast:connector::selected"`

	// Receiver gets the local copy of each broadcast, for the process's own subscribers, while it serves. Nil sends no
	// local copies.
	Receiver *Receiver

	// Codecs join the standard JSON codec in the chain that encodes broadcasts.
	Codecs []codec.Codec `group:"broadcast:codec"`

	// TracerProvider, MeterProvider and Propagator record a producer span per broadcast, carrying its context in the
	// frame, and count messages sent, when any is set. Each one absent is a no-op, never OpenTelemetry's global.
	TracerProvider trace.TracerProvider          `optional:"true"`
	MeterProvider  metric.MeterProvider          `optional:"true"`
	Propagator     propagation.TextMapPropagator `optional:"true"`
}

// Broadcaster sends values on topics to every replica of the service through the selected connector. It's safe for
// concurrent use.
type Broadcaster struct {
	connector Connector
	receiver  *Receiver
	chain     codec.Chain
	origin    string
	instr     *instruments

	mu  sync.RWMutex
	pub Publisher
}

// NewBroadcaster returns a Broadcaster that opens p.Connector's publish half when the app starts and closes it when
// the app stops. It draws the process's origin, the identifier every frame it sends carries, and hands it to
// p.Receiver, which drops frames carrying it when the connector echoes them back and sends its heartbeat through the
// Broadcaster. It fails when the codec chain can't
// be built (ErrUnreadableCodec, or codec.NewChain's errors).
func NewBroadcaster(p BroadcasterParams) (*Broadcaster, error) {
	chain, err := newChain(p.Codecs)
	if err != nil {
		return nil, err
	}

	instr, err := newInstruments(p.Config.Mode, p.TracerProvider, p.MeterProvider, p.Propagator)
	if err != nil {
		return nil, err
	}

	b := &Broadcaster{
		connector: p.Connector,
		receiver:  p.Receiver,
		chain:     chain,
		origin:    rand.Text(),
		instr:     instr,
	}

	if p.Receiver != nil {
		p.Receiver.origin = b.origin
		p.Receiver.broadcaster = b
	}

	p.Lifecycle.Append(fx.Hook{OnStart: b.open, OnStop: b.close})

	return b, nil
}

// Broadcast encodes v through the first codec in the chain that can encode it and sends it on topic to every replica.
// A nil error means the connector accepted the message, not that any replica received it: delivery is best-effort and
// at most once. Once the connector accepts it, the process's own subscribers of topic get it too, through the local
// copy, while the receiver serves. It fails with ErrInvalidTopic or ErrReservedTopic for a topic applications can't
// use, ErrEncodeFailed when the codec can't encode v, ErrNotStarted while the publish half isn't open, and the
// connector's error, in which case no local copy is made.
func (b *Broadcaster) Broadcast(ctx context.Context, topic string, v any) error {
	if err := checkTopic(topic); err != nil {
		return err
	}

	m := message{topic: topic, origin: b.origin, metadata: map[string]string{}}

	err := b.instr.publish(ctx, topic, m.metadata, func(ctx context.Context) error {
		c, _ := b.chain.Encoder(v)

		var body bytes.Buffer

		if err := c.Encode(&body, v); err != nil {
			return fmt.Errorf("%w: %T: %w", ErrEncodeFailed, v, err)
		}

		m.contentType, m.body = c.ContentType(), body.Bytes()

		return b.publish(ctx, m)
	})
	if err != nil {
		return err
	}

	if b.receiver != nil {
		b.receiver.enqueueOwn(ctx, m)
	}

	return nil
}

// heartbeat sends an empty-bodied frame on the heartbeat topic, with no local copy, spans or metrics.
func (b *Broadcaster) heartbeat(ctx context.Context) error {
	return b.publish(ctx, message{topic: heartbeatTopic, origin: b.origin})
}

// publish frames m and hands it to the publish half. It holds the read lock across Publish, so close waits for
// publishes in flight and a publish never runs on a closed publisher.
func (b *Broadcaster) publish(ctx context.Context, m message) error {
	b.mu.RLock()
	defer b.mu.RUnlock()

	pub := b.pub

	if pub == nil {
		return ErrNotStarted
	}

	f, err := frame(m)
	if err != nil {
		return err
	}

	if err = pub.Publish(ctx, m.topic, f); err != nil {
		return fmt.Errorf("publishing on %q: %w", m.topic, err)
	}

	return nil
}

// open opens the connector's publish half.
func (b *Broadcaster) open(ctx context.Context) error {
	pub, err := b.connector.OpenPublisher(ctx)
	if err != nil {
		return fmt.Errorf("opening publisher: %w", err)
	}

	b.mu.Lock()
	b.pub = pub
	b.mu.Unlock()

	return nil
}

// close closes the connector's publish half, if it's open, once the publishes in flight have returned: it waits for
// them whatever ctx says, relying on each Publish returning when its own context ends. Broadcasts after it fail with
// ErrNotStarted.
func (b *Broadcaster) close(ctx context.Context) error {
	b.mu.Lock()
	pub := b.pub
	b.pub = nil
	b.mu.Unlock()

	if pub == nil {
		return nil
	}

	if err := pub.Close(ctx); err != nil {
		return fmt.Errorf("closing publisher: %w", err)
	}

	return nil
}

// checkTopic returns ErrInvalidTopic for a topic that isn't plain, and ErrReservedTopic for one starting "broadcast.".
func checkTopic(topic string) error {
	if !plain(topic) {
		return fmt.Errorf("%w: %q", ErrInvalidTopic, topic)
	}

	if strings.HasPrefix(topic, reservedPrefix) {
		return fmt.Errorf("%w: %q", ErrReservedTopic, topic)
	}

	return nil
}
