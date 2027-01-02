package broadcast

import (
	"context"
	"maps"
	"slices"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// pickedBackend names the backend the app's [Config] picks, which the [Broadcaster] and the [Receiver] take.
const pickedBackend = `name:"broadcast:backend::picked"`

// localName is the name [ProvideLocal] registers the local backend under.
const localName = "local"

// backendKind is the kind of name a backend is registered under, in errors.
const backendKind = "backend"

// backends registers what carries the app's broadcasts, in the group group:"broadcast:backend::registered".
var backends = fxwiring.FactoriesOf[Backend](wiring, backendKind, ErrDuplicateBackend).Unnamed()

// Backend carries broadcast frames between a service's replicas. Its two halves open separately: the publish half when
// the [Broadcaster] starts, the subscribe half only when the [Receiver]'s runner starts, so a command that only
// broadcasts never subscribes. Building a Backend opens nothing: clients are built, files read and ports bound when a
// half opens, so a backend nothing opens costs nothing.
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
	// received it. It must return when ctx ends: a heartbeat's ctx ends after one interval so the next goes out on
	// time, and stopping the Broadcaster waits for publishes in flight before Close.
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

// NamedBackend is a [Backend] and the name it's registered under, which the [Broadcaster] and the [Receiver] take.
type NamedBackend struct {
	// Name labels spans and metrics, as broadcast.<name>. A [Receiver] needs no heartbeat on one named local.
	Name string

	// Backend is the backend itself, built and not opened.
	Backend Backend
}

// isLocal reports whether n is the local backend, whose messages never leave the process, so a [Receiver] on it needs no
// heartbeat: a [Local] whatever its name, or whatever is named local, such as a Local behind a wrapper.
func (n NamedBackend) isLocal() bool {
	switch n.Backend.(type) {
	case Local, *Local:
		return true
	default:
		return n.Name == localName
	}
}

// ProvideBackend registers the backend name, which [Config.Backend] may then pick. constructor can take anything fx can
// supply, and returns a factory, optionally followed by an error: a func taking the section the app's [Config] holds
// under name, of the backend's own section type, and returning the backend, any type implementing [Backend], optionally
// followed by an error. The factory checks its section, and runs once, only when the backend is picked and something uses
// the [Broadcaster] or the [Receiver], which share what it returns, given a zero section when the Config names none for
// it. A problem it returns fails startup under the section's key, so it returns configvalidator's errors as they are. It
// opens nothing, which the backend's halves do.
//
// anns are applied to constructor after ProvideBackend's own, and are for its inputs: [fx.ParamTags] to take a tagged
// dependency, or [fx.From]; one that tags the result fails startup with fx's error. An invalid name fails startup with
// [ErrInvalidName], a name registered twice with [ErrDuplicateBackend], and a constructor of another shape with
// [ErrInvalidBuild].
func ProvideBackend(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return backends.Provide(name, constructor, anns...)
}

// pickParams is the input of [pickBackend].
type pickParams struct {
	fx.In

	// Registered are the backends registered with [ProvideBackend].
	Registered []fxwiring.Factory[Backend] `group:"broadcast:backend::registered"`

	// Config is the app's [Config], from [ProvideConfig], or nil, which is as good as an empty one.
	Config configSource `name:"broadcast:config::provided" optional:"true"`
}

// backendBuild builds the backend the app's broadcasts go through.
type backendBuild func() (NamedBackend, error)

// pickBackend returns what builds the backend p.Config, the app's [Config], resolves to, building nothing. It fails
// with [ErrDuplicateBackend] for a backend registered twice, and with fxwiring's sentinels for a field of the app's
// backend sections that names no registered backend or holds another section type, and for a backend that doesn't
// resolve.
func pickBackend(p pickParams) (backendBuild, error) {
	var (
		given    string
		sections []fxwiring.Section
	)

	if p.Config != nil {
		given, sections = p.Config.choice()
	}

	registered, err := backends.Index(p.Registered, sections)
	if err != nil {
		return nil, err
	}

	name, err := wiring.Choose(backendKind, broadcastSection+".backend", given, slices.Collect(maps.Keys(registered)))
	if err != nil {
		return nil, err
	}

	return func() (NamedBackend, error) {
		backend, problem := registered[name].Build("", sections)
		if problem != nil {
			return NamedBackend{}, configvalidator.UnderKey(problem, broadcastSection, name)
		}

		return NamedBackend{Name: name, Backend: backend}, nil
	}, nil
}

// buildParams is the input of [buildBackend].
type buildParams struct {
	fx.In

	Build backendBuild
}

// buildBackend builds the picked backend, which fx asks for once something uses the [Broadcaster] or the [Receiver].
func buildBackend(p buildParams) (NamedBackend, error) {
	return p.Build()
}

// ProvideLocal registers [Local] as the backend local, for an app that may run as a single replica. No backend is
// registered unless the app lists one. It takes no settings: its section, which an app needn't name, is an empty struct.
func ProvideLocal() fx.Option {
	return ProvideBackend(localName, func() func(struct{}) Local {
		return func(struct{}) Local { return Local{} }
	})
}

// Local is the local backend, for a single replica: its publish half sends nowhere and its subscribe half receives
// nothing, so the process's own subscribers still run for its broadcasts through the receiver's local copy, and no other
// process receives them. It's both halves of itself, and safe for concurrent use.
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
