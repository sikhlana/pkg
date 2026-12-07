package broadcast

import (
	"context"
	"reflect"

	"go.uber.org/fx"
)

// SubscriberGroup is the fx group tag subscribers are registered in. ProvideSubscriber registers into it.
const SubscriberGroup = `group:"broadcast:subscriber"`

// builtSubscriber names a ProvideSubscriber constructor's result inside the private module that pairs it with its
// topic.
const builtSubscriber = `name:"broadcast:subscriber::built"`

// Subscriber is a handler for one topic, decoding each message into its own type. NewSubscriber builds one, and
// ProvideSubscriber registers one from the graph. A topic can have several subscribers in one process.
type Subscriber struct {
	topic    string
	typeName string
	skipSelf bool
	prepare  func() (target any, call func(ctx context.Context) error)
}

// SubscriberOption sets an optional behaviour of a subscriber.
type SubscriberOption func(*Subscriber)

// subscriberParams is the input of the adapter ProvideSubscriber registers to pair a built handler with its topic.
type subscriberParams[T any] struct {
	fx.In

	Handler func(ctx context.Context, msg T) error `name:"broadcast:subscriber::built"`
}

// SkipSelf makes a subscriber skip messages its own process broadcast. Without it, a process's subscribers run for
// its own broadcasts too, once, through the receiver's local copy.
func SkipSelf() SubscriberOption {
	return func(s *Subscriber) {
		s.skipSelf = true
	}
}

// NewSubscriber returns a Subscriber that decodes each message on topic into a new T through the broadcast codec
// chain and calls handler with it. When T is a pointer type, such as a generated proto message, it decodes into a new
// value of the type it points to. handler's error is logged and counted, never returned to the sender, and doesn't
// stop the topic's other subscribers. The topic is checked when the Receiver is built. A nil option is skipped.
func NewSubscriber[T any](
	topic string,
	handler func(ctx context.Context, msg T) error,
	opts ...SubscriberOption,
) Subscriber {
	s := Subscriber{
		topic:    topic,
		typeName: reflect.TypeFor[T]().String(),
		prepare: func() (any, func(context.Context) error) {
			var v T

			target := any(&v)

			if rt := reflect.TypeFor[T](); rt.Kind() == reflect.Pointer {
				v, _ = reflect.TypeAssert[T](reflect.New(rt.Elem()))
				target = v
			}

			return target, func(ctx context.Context) error { return handler(ctx, v) }
		},
	}

	for _, opt := range opts {
		if opt != nil {
			opt(&s)
		}
	}

	return s
}

// ProvideSubscriber registers the handler constructor builds from the graph as a subscriber of topic, as NewSubscriber
// describes. constructor can take any parameters fx can supply, and returns a func(context.Context, T) error,
// optionally followed by an error. An invalid or reserved topic fails startup with ErrInvalidTopic or
// ErrReservedTopic once the Receiver is built.
func ProvideSubscriber[T any](topic string, constructor any, opts ...SubscriberOption) fx.Option {
	return fx.Module(
		"broadcast",
		fx.Provide(fx.Private, fx.Annotate(constructor, fx.ResultTags(builtSubscriber))),
		fx.Provide(fx.Annotate(func(p subscriberParams[T]) Subscriber {
			return NewSubscriber(topic, p.Handler, opts...)
		}, fx.ResultTags(SubscriberGroup))),
	)
}
