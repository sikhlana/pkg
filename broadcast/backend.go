package broadcast

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.uber.org/fx"
)

// BackendGroup is the fx group tag backends are registered in. ProvideBackend registers into it, under the name
// Config.Mode selects a backend by.
const BackendGroup = `group:"broadcast:backend"`

// builtBackend names a ProvideBackend constructor's result inside the private module that pairs it with its name,
// and selectedBackend names the backend Config.Mode selects, which the Broadcaster and the Receiver take.
const (
	builtBackend    = `name:"broadcast:backend::built"`
	selectedBackend = `name:"broadcast:backend::selected"`
)

// localMode is the name the local backend is registered under.
const localMode = "local"

// Backend carries broadcast frames between a service's replicas. Its two halves open separately: the publish half
// when the Broadcaster starts, the subscribe half only when the Receiver's runner starts, so a command that only
// broadcasts never subscribes. Building a Backend opens nothing: clients are built, files read and ports bound when a
// half opens, so a backend the mode doesn't select costs nothing.
type Backend interface {
	// OpenPublisher opens the publish half. An error fails startup.
	OpenPublisher(ctx context.Context) (Publisher, error)

	// OpenSubscriber opens the subscribe half for topics, the heartbeat's included, returning once it's ready to
	// serve. An error fails startup.
	OpenSubscriber(ctx context.Context, topics []string) (Subscription, error)
}

// Publisher is a backend's open publish half.
type Publisher interface {
	// Publish sends frame on topic to every replica. A nil error means the backend accepted it, not that any replica
	// received it. It must return when ctx ends: stopping the Broadcaster waits for publishes in flight before Close.
	Publish(ctx context.Context, topic string, frame []byte) error

	// Close releases what OpenPublisher acquired.
	Close(ctx context.Context) error
}

// Subscription is a backend's open subscribe half.
type Subscription interface {
	// Serve hands every frame received on the subscribed topics to deliver until ctx ends, then returns nil or ctx's
	// error; any other error ends the receiver's runner. deliver returns quickly, never waiting on a subscriber, and
	// may be called from any goroutine, one call at a time or concurrently.
	Serve(ctx context.Context, deliver func(ctx context.Context, frame []byte)) error

	// Close releases what OpenSubscriber acquired.
	Close(ctx context.Context) error
}

// registration is a member of BackendGroup: a backend with the name it was registered under.
type registration struct {
	name    string
	backend Backend
}

// registrationParams is the input of the adapter ProvideBackend registers to pair a built backend with its name.
type registrationParams struct {
	fx.In

	Backend Backend `name:"broadcast:backend::built"`
}

// selectParams is the input of the selection Module runs.
type selectParams struct {
	fx.In

	Config   Config
	Backends []registration `group:"broadcast:backend"`
}

// ProvideBackend registers the backend constructor builds from the graph under name, for Config.Mode to select.
// constructor can take any parameters fx can supply, and returns any type that implements Backend, optionally
// followed by an error. Every registered backend is built when broadcast is, so a constructor only keeps its inputs;
// opening a half does the work. anns are applied to constructor after ProvideBackend's own fx.As and result tag,
// for its inputs and hooks: fx.ParamTags to take a tagged dependency, fx.From, fx.OnStart, fx.OnStop. One that repeats
// what ProvideBackend sets, by converting or tagging the result, fails startup with fx's error. An invalid name
// fails startup with ErrInvalidName, and a name registered twice with ErrDuplicateBackend.
func ProvideBackend(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := checkName(name); err != nil {
		return fx.Error(err)
	}

	return fx.Module(
		"broadcast",
		fx.Provide(fx.Private, fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(Backend)), fx.ResultTags(builtBackend)}, anns...)...,
		)),
		fx.Provide(fx.Annotate(func(p registrationParams) registration {
			return registration{name: name, backend: p.Backend}
		}, fx.ResultTags(BackendGroup))),
	)
}

// selectBackend returns the backend registered under p.Config.Mode. It fails with ErrDuplicateBackend for the
// first name, in sorted order, registered twice, and with ErrUnknownMode when no backend has the mode's name.
func selectBackend(p selectParams) (Backend, error) {
	names := make([]string, 0, len(p.Backends))

	for _, r := range p.Backends {
		names = append(names, r.name)
	}

	slices.Sort(names)

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateBackend, names[i])
		}
	}

	for _, r := range p.Backends {
		if r.name == p.Config.Mode {
			return r.backend, nil
		}
	}

	return nil, fmt.Errorf("%w: %q, registered: %s", ErrUnknownMode, p.Config.Mode, strings.Join(names, ", "))
}

// checkName returns ErrInvalidName for a name that isn't plain.
func checkName(name string) error {
	if !plain(name) {
		return fmt.Errorf("%w: %q", ErrInvalidName, name)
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

// Local is the backend Module registers as local, for a single replica: its publish half sends nowhere and its
// subscribe half receives nothing, so the process's own subscribers still run for its broadcasts through the
// receiver's local copy, and no other process receives them. It's both halves of itself, and safe for concurrent use.
type Local struct{}

// OpenPublisher returns a publish half that discards every frame.
func (Local) OpenPublisher(context.Context) (Publisher, error) {
	return Local{}, nil
}

// OpenSubscriber returns a subscribe half that receives nothing.
func (Local) OpenSubscriber(context.Context, []string) (Subscription, error) {
	return Local{}, nil
}

// Publish discards the frame.
func (Local) Publish(context.Context, string, []byte) error {
	return nil
}

// Serve waits for ctx to end, delivering nothing, and returns nil.
func (Local) Serve(ctx context.Context, _ func(context.Context, []byte)) error {
	<-ctx.Done()

	return nil
}

// Close does nothing.
func (Local) Close(context.Context) error {
	return nil
}
