package broadcast

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.uber.org/fx"
)

// ConnectorGroup is the fx group tag connectors are registered in. ProvideConnector registers into it, under the name
// Config.Mode selects a connector by.
const ConnectorGroup = `group:"broadcast:connector"`

// builtConnector names a ProvideConnector constructor's result inside the private module that pairs it with its name,
// and selectedConnector names the connector Config.Mode selects, which the Broadcaster and the Receiver take.
const (
	builtConnector    = `name:"broadcast:connector::built"`
	selectedConnector = `name:"broadcast:connector::selected"`
)

// localMode is the name the local connector is registered under.
const localMode = "local"

// Connector carries broadcast frames between a service's replicas. Its two halves open separately: the publish half
// when the Broadcaster starts, the subscribe half only when the Receiver's runner starts, so a command that only
// broadcasts never subscribes. Building a Connector opens nothing: clients are built, files read and ports bound when a
// half opens, so a connector the mode doesn't select costs nothing.
type Connector interface {
	// OpenPublisher opens the publish half. An error fails startup.
	OpenPublisher(ctx context.Context) (Publisher, error)

	// OpenSubscriber opens the subscribe half for topics, the heartbeat's included, returning once it's ready to
	// serve. An error fails startup.
	OpenSubscriber(ctx context.Context, topics []string) (Subscription, error)
}

// Publisher is a connector's open publish half.
type Publisher interface {
	// Publish sends frame on topic to every replica. A nil error means the connector accepted it, not that any replica
	// received it. It must return when ctx ends: stopping the Broadcaster waits for publishes in flight before Close.
	Publish(ctx context.Context, topic string, frame []byte) error

	// Close releases what OpenPublisher acquired.
	Close(ctx context.Context) error
}

// Subscription is a connector's open subscribe half.
type Subscription interface {
	// Serve hands every frame received on the subscribed topics to deliver until ctx ends, then returns nil or ctx's
	// error; any other error ends the receiver's runner. deliver returns quickly, never waiting on a subscriber, and
	// may be called from any goroutine, one call at a time or concurrently.
	Serve(ctx context.Context, deliver func(ctx context.Context, frame []byte)) error

	// Close releases what OpenSubscriber acquired.
	Close(ctx context.Context) error
}

// registration is a member of ConnectorGroup: a connector with the name it was registered under.
type registration struct {
	name      string
	connector Connector
}

// registrationParams is the input of the adapter ProvideConnector registers to pair a built connector with its name.
type registrationParams struct {
	fx.In

	Connector Connector `name:"broadcast:connector::built"`
}

// selectParams is the input of the selection Module runs.
type selectParams struct {
	fx.In

	Config     Config
	Connectors []registration `group:"broadcast:connector"`
}

// ProvideConnector registers the connector constructor builds from the graph under name, for Config.Mode to select.
// constructor can take any parameters fx can supply, and returns any type that implements Connector, optionally
// followed by an error. Every registered connector is built when broadcast is, so a constructor only keeps its inputs;
// opening a half does the work. anns are applied to constructor after ProvideConnector's own fx.As and result tag,
// for its inputs and hooks: fx.ParamTags to take a tagged dependency, fx.From, fx.OnStart, fx.OnStop. One that repeats
// what ProvideConnector sets, by converting or tagging the result, fails startup with fx's error. An invalid name
// fails startup with ErrInvalidName, and a name registered twice with ErrDuplicateConnector.
func ProvideConnector(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := checkName(name); err != nil {
		return fx.Error(err)
	}

	return fx.Module(
		"broadcast",
		fx.Provide(fx.Private, fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(Connector)), fx.ResultTags(builtConnector)}, anns...)...,
		)),
		fx.Provide(fx.Annotate(func(p registrationParams) registration {
			return registration{name: name, connector: p.Connector}
		}, fx.ResultTags(ConnectorGroup))),
	)
}

// selectConnector returns the connector registered under p.Config.Mode. It fails with ErrDuplicateConnector for the
// first name, in sorted order, registered twice, and with ErrUnknownMode when no connector has the mode's name.
func selectConnector(p selectParams) (Connector, error) {
	names := make([]string, 0, len(p.Connectors))

	for _, r := range p.Connectors {
		names = append(names, r.name)
	}

	slices.Sort(names)

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateConnector, names[i])
		}
	}

	for _, r := range p.Connectors {
		if r.name == p.Config.Mode {
			return r.connector, nil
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

// Local is the connector Module registers as local, for a single replica: its publish half sends nowhere and its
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
