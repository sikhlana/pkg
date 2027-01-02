package queue

import (
	"maps"
	"reflect"
	"slices"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// queueSection is the config key the errors about queue's operator config name keys beneath.
const queueSection = "queue"

// DefaultConcurrency is how many attempts at a queue's messages run at once when neither the queue's entry under
// [BrokerConfig.Queues] nor [BrokerConfig.Concurrency] sets it.
const DefaultConcurrency = 1

// Config is queue's operator config: each declared broker's [BrokerConfig], by the broker's name, the keys under the
// app's queue section. S is the app's struct of backend sections, one field per backend that takes one, tagged with the
// backend's name and marked validate:"-", so the section of a backend a broker isn't on is never checked. A key naming
// no declared broker fails startup with [ErrUndeclared]; a declared broker with no entry behaves as one whose entry is
// empty. [ProvideConfig] hands it to queue.
//
// It holds which backend carries each broker's messages and how many attempts at once a process runs, which follow the
// infrastructure the operator runs. The rest of a queue's policy is the developer's: [Settings] and [WithPolicy].
type Config[S any] map[string]BrokerConfig[S]

// BrokerConfig is one broker's entry: the backend it's on, how many attempts at once a process runs, and the app's
// backend sections, squashed beside them so each sits under its backend's name.
type BrokerConfig[S any] struct {
	// Backend names the backend that carries the broker's messages, among those the app lists: unset, the only one; with
	// several, it's required.
	Backend string `mapstructure:"backend"`

	// Concurrency is how many attempts at a queue's messages run at once, for every queue of the broker its entry in
	// [BrokerConfig.Queues] doesn't override. Zero means unset.
	Concurrency int `mapstructure:"concurrency" validate:"gte=0"`

	// Queues overrides [BrokerConfig.Concurrency] per queue, by name. A key naming no queue with a handler on the broker
	// fails building the app with [ErrUndeclared].
	Queues map[string]Limits `mapstructure:"queues" validate:"dive"`

	// Backends holds the app's backend sections. Only the one under the backend [BrokerConfig.Backend] resolves to is
	// checked, once something sends to the broker or runs its worker.
	Backends S `mapstructure:",squash"`
}

// Limits is the operator's config for one queue, under [BrokerConfig.Queues]: what follows from the capacity the
// queue's consumers have.
type Limits struct {
	// Concurrency is how many attempts at the queue's messages run at once. Zero means unset: [BrokerConfig.Concurrency],
	// then [DefaultConcurrency].
	Concurrency int `mapstructure:"concurrency" validate:"gte=0"`
}

// brokerLimits is what [BrokerConfig.Validate] checks, with the tags the entry's own fields carry.
type brokerLimits struct {
	Concurrency int               `mapstructure:"concurrency" validate:"gte=0"`
	Queues      map[string]Limits `mapstructure:"queues"      validate:"dive"`
}

// Validate returns what's wrong with c's concurrency and its queues'. The tags of an entry in a map are reached only
// through a dive tag on the app's own field, which an app can leave out; a method is called either way.
func (c BrokerConfig[S]) Validate() error {
	return configvalidator.Validate(&brokerLimits{Concurrency: c.Concurrency, Queues: c.Queues})
}

// ProvideConfig gives [Module] the app's [Config], which constructor returns: a func taking anything fx can supply and
// returning a Config[S], optionally followed by an error. anns are applied to constructor after ProvideConfig's own, for
// its inputs; one that tags the result fails startup with fx's error. A constructor returning anything else, such as a
// pointer to a Config, or a Config whose S isn't a struct, fails startup with [ErrInvalidBuild], naming the type, and one
// whose inputs the app doesn't provide fails it with fx's error. Without ProvideConfig, every broker's entry is empty.
func ProvideConfig(constructor any, anns ...fx.Annotation) fx.Option {
	return wiring.ProvideConfig(constructor, configSource.sectionsType, anns...)
}

// configSource is a [Config] of any backend sections, as [ProvideConfig] hands it to [Module].
type configSource interface {
	// sectionsType returns the type of the app's backend sections.
	sectionsType() reflect.Type

	// appSections returns the app's backend sections as an empty entry holds them.
	appSections() []fxwiring.Section

	// entries returns each configured broker's entry, by name.
	entries() map[string]brokerEntry
}

// brokerEntry is a [BrokerConfig] of any backend sections.
type brokerEntry struct {
	backend     string
	concurrency int
	queues      map[string]Limits
	sections    []fxwiring.Section
}

// sectionsType returns S.
func (Config[S]) sectionsType() reflect.Type {
	return reflect.TypeFor[S]()
}

// appSections returns the sections of a zero S.
func (Config[S]) appSections() []fxwiring.Section {
	var zero S

	return fxwiring.SectionsOf(zero, configvalidator.KeySegment)
}

// entries returns each configured broker's entry, with the sections of its S.
func (c Config[S]) entries() map[string]brokerEntry {
	out := make(map[string]brokerEntry, len(c))

	for name, b := range c {
		out[name] = brokerEntry{
			backend:     b.Backend,
			concurrency: b.Concurrency,
			queues:      b.Queues,
			sections:    fxwiring.SectionsOf(b.Backends, configvalidator.KeySegment),
		}
	}

	return out
}

// configParams is the input of what reads the app's [Config].
type configParams struct {
	fx.In

	Config configSource `name:"queue:config::provided" optional:"true"`
}

// configuredBrokers returns the broker names the keys under the queue section give, for [fxwiring.Wiring.CheckNames].
func configuredBrokers(p configParams) []string {
	if p.Config == nil {
		return nil
	}

	return slices.Collect(maps.Keys(p.Config.entries()))
}
