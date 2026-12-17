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

	// Lifecycle opens the backend's publish half when the app starts and closes it when the app stops.
	Lifecycle fx.Lifecycle

	// Config names the backend's mode, which labels the broadcaster's spans and metrics as it's given: Module resolves
	// an unset mode first, while a Broadcaster built by hand with an unset mode labels them with the empty mode.
	Config Config

	// Backend is the backend Config.Mode selects. Module selects it from the registered backends.
	Backend Backend `name:"broadcast:backend::selected"`

	// Receiver gets the local copy of each broadcast, for the process's own subscribers, while it serves, and holds
	// the topics the app's subscribers subscribe to, the only ones Broadcast sends on. Nil sends no local copies and
	// refuses every topic.
	Receiver *Receiver

	// Codecs join the standard JSON codec in the chain that encodes broadcasts.
	Codecs []codec.Codec `group:"broadcast:codec"`

	// TracerProvider, MeterProvider and Propagator record a producer span per broadcast, carrying its context in the
	// frame, and count messages sent, when any is set. Each one absent is a no-op, never OpenTelemetry's global.
	TracerProvider trace.TracerProvider          `optional:"true"`
	MeterProvider  metric.MeterProvider          `optional:"true"`
	Propagator     propagation.TextMapPropagator `optional:"true"`
}

// Broadcaster sends values on topics to every replica of the service through the selected backend. It's safe for
// concurrent use.
type Broadcaster struct {
	backend  Backend
	receiver *Receiver
	chain    codec.Chain
	origin   string
	instr    *instruments

	mu  sync.RWMutex
	pub Publisher
}

// NewBroadcaster returns a Broadcaster that opens p.Backend's publish half when the app starts and closes it when
// the app stops. It draws the process's origin, the identifier every frame it sends carries, and hands it to
// p.Receiver, which drops frames carrying it when the backend echoes them back and sends its heartbeat through the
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
		backend:  p.Backend,
		receiver: p.Receiver,
		chain:    chain,
		origin:   rand.Text(),
		instr:    instr,
	}

	if p.Receiver != nil {
		p.Receiver.origin = b.origin
		p.Receiver.broadcaster = b
	}

	p.Lifecycle.Append(fx.Hook{OnStart: b.open, OnStop: b.close})

	return b, nil
}

// Broadcast encodes v through the first codec in the chain that can encode it and sends it on topic to every replica.
// A nil error means the backend accepted the message, not that any replica received it: delivery is best-effort and
// at most once. Once the backend accepts it, the process's own subscribers of topic get it too, through the local
// copy, while the receiver serves. It fails with ErrInvalidTopic or ErrReservedTopic for a topic applications can't
// use, then with [ErrUndeclared] for a topic no subscriber in the app subscribes to, whether or not the receiver runs,
// sending nothing either way; with ErrEncodeFailed when the codec can't encode v, ErrNotStarted while the publish half
// isn't open, and the backend's error, in which case no local copy is made.
func (b *Broadcaster) Broadcast(ctx context.Context, topic string, v any) error {
	if err := checkTopic(topic); err != nil {
		return err
	}

	// A topic no subscriber has, perhaps built from input, is traced and counted under a fixed destination, so it can't
	// inflate the span names and the metric's cardinality.
	if !b.receiver.subscribed(topic) {
		err := fmt.Errorf("%w: broadcast: no subscriber subscribes to topic %q", ErrUndeclared, topic)

		return b.instr.publish(ctx, unsubscribedDestination, map[string]string{}, func(context.Context) error {
			return err
		})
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

// open opens the backend's publish half.
func (b *Broadcaster) open(ctx context.Context) error {
	pub, err := b.backend.OpenPublisher(ctx)
	if err != nil {
		return fmt.Errorf("opening publisher: %w", err)
	}

	b.mu.Lock()
	b.pub = pub
	b.mu.Unlock()

	return nil
}

// close closes the backend's publish half, if it's open, once the publishes in flight have returned: it waits for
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

// plain reports whether s is non-empty and holds only ASCII letters, digits, "-", "_" and ".".
func plain(s string) bool {
	if s == "" {
		return false
	}

	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}

	return true
}
