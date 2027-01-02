package queue

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/codec"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// brokerKind is the kind queue declares its brokers under, which operator config names.
const brokerKind = "broker"

// brokerGroup is the private group tag [ProvideBroker] declares brokers in.
const brokerGroup = `group:"queue:broker::provided"`

// ProvideBroker declares the broker name, one the app sends to or receives from, so operator config may configure it
// under the queue section, [Brokers.Sender] hands out its sender, and handlers, declared queues and a runner may name
// it. Its backend resolves at startup, as its entry in [Config] says. It provides the broker's [*Worker] under the tag
// [WorkerNameTag] gives, built only when something asks for it. An invalid name fails startup with [ErrInvalidName], and
// a name declared twice with fx's error, naming the broker's worker.
func ProvideBroker(name string) fx.Option {
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	return wiring.Module(
		fx.Provide(
			fx.Annotate(
				func(r *registry, c *shared, s workerSettings, direct, provided []Handler) (*Worker, error) {
					return r.worker(name, c, Settings(s), slices.Concat(handlersOn(name, direct), provided))
				},
				fx.ParamTags("", "", "", HandlerGroup, providedHandlers(name)),
				fx.ResultTags(WorkerNameTag(name)),
			),
			fx.Annotate(
				func(r *registry, c *shared) (*Producer, error) { return r.producer(name, c) },
				fx.ResultTags(builtProducer(name)),
			),
		),
		wiring.Declare(brokerKind, name),
		fx.Supply(fx.Annotate(name, fx.ResultTags(brokerGroup))),
	)
}

// builtProducer names the broker's [*Producer] in the graph, for its runner, which needs the real one wherever a test
// has decorated [*Brokers] with other senders.
func builtProducer(broker string) string {
	return fmt.Sprintf(`name:"queue:producer::built:%s"`, broker)
}

// Brokers hands out the senders of the app's brokers, by the broker's name. It's safe for concurrent use.
type Brokers struct {
	// sender returns the sender of the broker name, which follows the name rule.
	sender func(name string) (Sender, error)
}

// NewBrokers returns the [Brokers] over senders, by their brokers' names, for an app without fx, each one a [*Producer]
// built by hand, or for a test that swaps its spies in with [fx.Decorate]. Under fx, [Module] builds its own from the
// brokers the app declares.
func NewBrokers(senders map[string]Sender) *Brokers {
	senders = maps.Clone(senders)

	return &Brokers{sender: func(name string) (Sender, error) {
		s, ok := senders[name]

		if !ok {
			return nil, undeclaredBroker(name, slices.Sorted(maps.Keys(senders)))
		}

		return s, nil
	}}
}

// brokersParams is the input of [newBrokers].
type brokersParams struct {
	fx.In

	Registry *registry
	Shared   *shared
}

// newBrokers returns the [Brokers] over the app's declared brokers.
func newBrokers(p brokersParams) *Brokers {
	return &Brokers{sender: func(name string) (Sender, error) {
		producer, err := p.Registry.producer(name, p.Shared)
		if err != nil {
			return nil, err
		}

		return producer, nil
	}}
}

// Sender returns the sender of the broker name, the same one for every call with the name. Ask for it while the app is
// built, in the constructor of what sends, so that the broker opens for sending before its user's start hook runs and
// closes after its user's stop hook has. A broker nothing asks for, and whose worker doesn't run, isn't connected to.
//
// It fails with [ErrInvalidName] for a name that breaks the name rule, with [ErrUndeclared] for a broker no code
// declares, with each problem the backend finds in the broker's section, under its key, and with [ErrStarted] while the
// app runs for a broker that isn't open for sending.
func (b *Brokers) Sender(name string) (Sender, error) {
	if err := wiring.CheckName(name); err != nil {
		return nil, err
	}

	return b.sender(name)
}

// undeclaredBroker returns the [ErrUndeclared] for the broker name, which isn't among those declared, sorted.
func undeclaredBroker(name string, declared []string) error {
	return fmt.Errorf("%w: queue: no broker %q is declared; %s", ErrUndeclared, name, nameList("declared", declared))
}

// registryParams is the input of [newRegistry]. Every command that lists [Module] builds it, for [checkBrokers], so it
// holds only what the checks need, and what sending and receiving take is in [sharedParams]. None of it may depend on
// [HandlerGroup], whose handlers may take the [*Brokers] built over the registry.
type registryParams struct {
	fx.In

	Lifecycle fx.Lifecycle

	// Backends are the backends registered with [ProvideBackend].
	Backends []fxwiring.Factory[Backend] `group:"queue:backend::registered"`

	// Brokers are the names declared with [ProvideBroker].
	Brokers []string `group:"queue:broker::provided"`

	// Queues are those [ProvideHandler] and [DeclareQueue] declare for sending, each with its broker.
	Queues []brokerQueue `group:"queue:queue::sendable"`

	// Config is the app's [Config], from [ProvideConfig], or nil, every broker's entry then being empty.
	Config configSource `name:"queue:config::provided" optional:"true"`
}

// sharedParams is the input of [newShared], which depends on [HandlerGroup] no more than the registry does.
type sharedParams struct {
	fx.In

	Codecs         []codec.Codec                 `group:"queue:codec"`
	Logger         *slog.Logger                  `                    optional:"true"`
	TracerProvider trace.TracerProvider          `                    optional:"true"`
	MeterProvider  metric.MeterProvider          `                    optional:"true"`
	Propagator     propagation.TextMapPropagator `                    optional:"true"`
}

// shared is what every producer and worker takes alike. It's apart from the registry so that the app's codec, logger and
// telemetry constructors run only in a command that asks for [*Brokers] or for a broker's worker or runner.
type shared struct {
	params sharedParams
}

// newShared returns p as the brokers' producers and workers take it.
func newShared(p sharedParams) *shared {
	return &shared{params: p}
}

// registry holds the app's declared brokers, and builds each one's backend and producer when something first needs it.
type registry struct {
	// lifecycle opens and closes the brokers for sending.
	lifecycle fx.Lifecycle

	// brokers holds the declared brokers by name; names holds their names, sorted.
	brokers map[string]*broker
	names   []string

	// stops has the workers the command runs stop together.
	stops workerStops

	// mu guards the fields below, and every broker's queues, backend and producer.
	mu      sync.Mutex
	running bool

	// waits is whether the hook that waits for the producers to close has joined the lifecycle, and closing has the result
	// of each one the stop has reached, which closes in the background.
	waits   bool
	closing []<-chan error
}

// brokerQueue is a queue on one of the app's brokers.
type brokerQueue struct {
	broker string
	queue  string
}

// broker is a declared broker.
type broker struct {
	name  string
	entry brokerEntry

	// build builds the broker's backend from its section.
	build func() (Backend, error)

	// queues are those the app sends to on the broker.
	queues []string

	// backend is the backend the broker resolved to, whose [NamedBackend.Backend] is nil until it's built, and producer is
	// nil until something asks for it.
	backend  NamedBackend
	producer *Producer
}

// newRegistry returns the registry of p's declared brokers, each on the backend its entry resolves to, building none.
// It fails with [ErrDuplicateBackend] for a backend registered twice, with fxwiring's sentinels for a field of the app's
// backend sections that names no registered backend or holds another section type, and then with each broker's backend
// that doesn't resolve, joined. Which brokers the app's queues, handlers and runners name is for [checkBrokers].
func newRegistry(p registryParams) (*registry, error) {
	var (
		entries  map[string]brokerEntry
		sections []fxwiring.Section
	)

	if p.Config != nil {
		entries, sections = p.Config.entries(), p.Config.appSections()
	}

	registered, err := backends.Index(p.Backends, sections)
	if err != nil {
		return nil, err
	}

	r := &registry{
		lifecycle: p.Lifecycle,
		brokers:   make(map[string]*broker, len(p.Brokers)),
		names:     slices.Sorted(slices.Values(p.Brokers)),
	}

	var errs []error

	for _, name := range r.names {
		b, problem := newBroker(name, entries[name], registered)
		if problem != nil {
			errs = append(errs, problem)

			continue
		}

		r.brokers[name] = b
	}

	if err = errors.Join(errs...); err != nil {
		return nil, err
	}

	for _, q := range p.Queues {
		if b, ok := r.brokers[q.broker]; ok {
			b.queues = append(b.queues, q.queue)
		}
	}

	p.Lifecycle.Append(fx.StartStopHook(r.start, r.rest))

	return r, nil
}

// newBroker returns the broker name, on the backend entry resolves to among registered.
func newBroker(name string, entry brokerEntry, registered map[string]fxwiring.Factory[Backend]) (*broker, error) {
	backend, err := wiring.Choose(backendKind, queueSection+"."+name+".backend", entry.backend,
		slices.Collect(maps.Keys(registered)))
	if err != nil {
		return nil, err
	}

	return &broker{
		name:    name,
		entry:   entry,
		backend: NamedBackend{Name: backend},
		build: func() (Backend, error) {
			built, problem := registered[backend].Build(name, entry.sections)
			if problem != nil {
				return nil, configvalidator.UnderKey(problem, queueSection, name, backend)
			}

			return built, nil
		},
	}, nil
}

// find returns the broker name, failing with [ErrUndeclared] when nothing declares it.
func (r *registry) find(name string) (*broker, error) {
	b, ok := r.brokers[name]

	if !ok {
		return nil, undeclaredBroker(name, r.names)
	}

	return b, nil
}

// producer returns the producer of the broker name, the same one for every call, building it from c the first time. That's
// when its hook joins the lifecycle, so the broker opens before whatever asked for it, and takes sends until that has
// stopped. It fails with [ErrStarted] while the app runs for a producer nothing had asked for, which would never open.
func (r *registry) producer(name string, c *shared) (*Producer, error) {
	b, err := r.find(name)
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if b.producer != nil {
		return b.producer, nil
	}

	if r.running {
		return nil, fmt.Errorf("%w: %q", ErrStarted, name)
	}

	backend, err := b.built()
	if err != nil {
		return nil, err
	}

	p, err := newProducer(ProducerParams{
		Broker:         name,
		Backend:        backend,
		Queues:         b.queues,
		Codecs:         c.params.Codecs,
		TracerProvider: c.params.TracerProvider,
		MeterProvider:  c.params.MeterProvider,
		Propagator:     c.params.Propagator,
	})
	if err != nil {
		return nil, err
	}

	b.producer = p

	// The hook that waits comes just before the first producer's, not with the registry's own, which [Module] appends
	// before the app's invokes have hooked anything. So whatever was hooked before the first broker opens stops after them
	// all.
	if !r.waits {
		r.waits = true
		r.lifecycle.Append(fx.StopHook(r.wait))
	}

	r.lifecycle.Append(fx.StartStopHook(p.open, func(ctx context.Context) { r.startClosing(ctx, p) }))

	return p, nil
}

// startClosing has p take no more sends and close in the background, which [registry.wait] waits for. fx runs stop
// hooks one after the other, so a producer closed by its own hook would take what a broker that's down costs, or a send
// blocked on it, from every broker and user that stops after it.
func (r *registry) startClosing(ctx context.Context, p *Producer) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.closing = append(r.closing, p.startClosing(ctx))
}

// wait waits for every producer to have closed, or been given up on, so that what stops later, a telemetry flush say, runs
// after them. It returns what failed to close, each error naming its broker.
func (r *registry) wait() error {
	r.mu.Lock()
	closing := r.closing
	r.closing = nil
	r.mu.Unlock()

	errs := make([]error, 0, len(closing))

	for _, closed := range closing {
		errs = append(errs, <-closed)
	}

	return errors.Join(errs...)
}

// worker returns a new worker for handlers, all of them on the broker name, built from c with the concurrency the broker's
// entry gives. It opens nothing, nor does it have the broker opened for sending, which its runner does.
func (r *registry) worker(name string, c *shared, s Settings, handlers []Handler) (*Worker, error) {
	b, err := r.find(name)
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	backend, err := b.built()
	r.mu.Unlock()

	if err != nil {
		return nil, err
	}

	return NewWorker(s, WorkerParams{
		Broker:         name,
		Backend:        backend,
		Concurrency:    b.entry.concurrency,
		Queues:         b.entry.queues,
		Handlers:       handlers,
		Codecs:         c.params.Codecs,
		Logger:         c.params.Logger,
		TracerProvider: c.params.TracerProvider,
		MeterProvider:  c.params.MeterProvider,
		Propagator:     c.params.Propagator,
	})
}

// declare declares queues for sending on the broker name, to its producer too when it's built already.
func (r *registry) declare(name string, queues []string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	b := r.brokers[name]
	b.queues = append(b.queues, queues...)

	if b.producer != nil {
		b.producer.declare(queues)
	}
}

// start marks the app as running, so a producer nothing asked for before can't be asked for.
func (r *registry) start() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.running = true
}

// rest marks the app as not running, once every producer has closed.
func (r *registry) rest() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.running = false
}

// built returns b's backend, building it the first time. The registry's lock is held.
func (b *broker) built() (NamedBackend, error) {
	if b.backend.Backend == nil {
		backend, err := b.build()
		if err != nil {
			return NamedBackend{}, err
		}

		b.backend.Backend = backend
	}

	return b.backend, nil
}

// checkParams is the input of [checkBrokers].
type checkParams struct {
	fx.In

	Registry *registry

	// Registered are the queues [ProvideHandler] registers handlers on, without building them, and Direct the handlers
	// in [HandlerGroup].
	Registered []brokerQueue `group:"queue:handler::registered"`
	Direct     []Handler     `group:"queue:handler"`

	// Queues are those declared for sending, and Runners the brokers whose worker the command runs.
	Queues  []brokerQueue `group:"queue:queue::sendable"`
	Runners []string      `group:"queue:runner::registered"`
}

// checkBrokers checks what the app's handlers, declared queues and runners name, in every command and building no
// handler [ProvideHandler] registers: [ErrInvalidQueue] for a [HandlerGroup] handler's malformed queue name, which
// ProvideHandler checks itself; [ErrUndeclared] for a broker nothing declares; [ErrDuplicateHandler] for a queue handled
// twice on one broker; then ErrUndeclared for each key under a broker's queues naming no queue handled on it. It then
// declares HandlerGroup's queues for sending.
func checkBrokers(p checkParams) error {
	direct := make([]brokerQueue, 0, len(p.Direct))

	for _, h := range p.Direct {
		if err := checkQueue(h.queue); err != nil {
			return fmt.Errorf("registering handler: %w", err)
		}

		direct = append(direct, brokerQueue{broker: h.broker, queue: h.queue})
	}

	handled := slices.SortedFunc(slices.Values(slices.Concat(direct, p.Registered)), brokerQueue.compare)

	for _, q := range handled {
		if _, err := p.Registry.find(q.broker); err != nil {
			return fmt.Errorf("registering handler on queue %q: %w", q.queue, err)
		}
	}

	for _, q := range slices.SortedFunc(slices.Values(p.Queues), brokerQueue.compare) {
		if _, err := p.Registry.find(q.broker); err != nil {
			return fmt.Errorf("declaring queue %q: %w", q.queue, err)
		}
	}

	for _, name := range slices.Sorted(slices.Values(p.Runners)) {
		if _, err := p.Registry.find(name); err != nil {
			return fmt.Errorf("running worker: %w", err)
		}
	}

	var errs []error

	for _, name := range p.Registry.names {
		on := queuesOn(name, handled)

		if err := checkHandlerQueues(name, on); err != nil {
			return err
		}

		errs = append(errs, checkEntries(name, p.Registry.brokers[name].entry.queues, on))
	}

	if err := errors.Join(errs...); err != nil {
		return err
	}

	for _, name := range p.Registry.names {
		p.Registry.declare(name, queuesOn(name, direct))
	}

	return nil
}

// queuesOn returns the names of those of queues on the broker name.
func queuesOn(name string, queues []brokerQueue) []string {
	var on []string

	for _, q := range queues {
		if q.broker == name {
			on = append(on, q.queue)
		}
	}

	return on
}

// compare orders queues by broker, then by name.
func (q brokerQueue) compare(other brokerQueue) int {
	return cmp.Or(cmp.Compare(q.broker, other.broker), cmp.Compare(q.queue, other.queue))
}
