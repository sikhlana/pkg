package cache

import (
	"fmt"
	"maps"
	"reflect"
	"slices"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// instanceKind is the kind cache declares its instances under, which operator config names.
const instanceKind = "instance"

// cacheSection is the config key the errors about cache's operator config name keys beneath.
const cacheSection = "cache"

// instanceGroup is the private group tag [ProvideInstance] declares instances in.
const instanceGroup = `group:"cache:instance::provided"`

// replacedGroup is the private group tag [ReplaceStore] adds its doubles to.
const replacedGroup = `group:"cache:store::replaced"`

// InstanceOption sets how [ProvideInstance] declares an instance.
type InstanceOption func(*instanceDecl)

// PinStore pins the instance to the store named store, which it then uses whatever other stores are listed, with no
// store key needed in its entry: one naming the pinned store is accepted, and one naming any other fails startup with
// [ErrPinnedStore]. A pinned store nobody registered fails startup with [ErrUndeclared], and an invalid name, an empty
// one included, with [ErrInvalidName].
func PinStore(store string) InstanceOption {
	return func(d *instanceDecl) {
		d.pin = store
		d.pinned = true
	}
}

// instanceDecl is a declared instance: its name, the store it's pinned to, or "", and whether PinStore was given, so
// an empty pin fails rather than pinning nothing.
type instanceDecl struct {
	name   string
	pin    string
	pinned bool
}

// ProvideInstance declares the cache instance name, so operator config may configure it under the cache section and
// [Caches.Cache] hands out a cache over it. Its store resolves at startup, as opts and its entry in [Config] say. An
// invalid name fails startup with [ErrInvalidName], and a name declared twice, plainly or through a store module's own
// declaration, with [ErrDuplicateInstance].
func ProvideInstance(name string, opts ...InstanceOption) fx.Option {
	d := instanceDecl{name: name}

	for _, opt := range opts {
		opt(&d)
	}

	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	if d.pinned {
		if err := wiring.CheckName(d.pin); err != nil {
			return fx.Error(fmt.Errorf("pinning instance %q: %w", name, err))
		}
	}

	return fx.Options(
		wiring.Declare(instanceKind, name),
		fx.Supply(fx.Annotate(d, fx.ResultTags(instanceGroup))),
	)
}

// ReplaceStore puts s in place of the store of the declared instance named instance, for a test's double: the
// instance's entry then picks nothing, its sections aren't checked and no store is built for it, one pinned to a store
// included, so a test needs no config for it. The other instances stay as they are, and the stores the app's sections
// name must still be listed: a test that gives the app's [Config] and leaves a store's module out fails startup with
// [ErrUndeclared]. [Caches] opens and closes s as it would the instance's own store. An invalid name fails startup with
// [ErrInvalidName], an instance nothing declares with [ErrUndeclared], and one replaced twice with
// [ErrDuplicateInstance].
func ReplaceStore(instance string, s Store) fx.Option {
	if err := wiring.CheckName(instance); err != nil {
		return fx.Error(fmt.Errorf("replacing an instance's store: %w", err))
	}

	return fx.Supply(fx.Annotate(namedStore{name: instance, store: s}, fx.ResultTags(replacedGroup)))
}

// ProvideConfig gives [Module] the app's [Config], which constructor returns: a func taking anything fx can supply and
// returning a Config[S], optionally followed by an error. Each instance's store is handed its section from the field of
// S tagged with the store's name, in one pass at startup. anns are applied to constructor after ProvideConfig's own, for
// its inputs; one that tags the result fails startup with fx's error. A constructor returning anything else, a pointer to
// a Config included, or a Config whose S isn't a struct, fails startup with [ErrInvalidBuild], naming the type, and one
// whose inputs the app doesn't provide fails it with fx's error. Without ProvideConfig, every instance's entry is empty.
func ProvideConfig(constructor any, anns ...fx.Annotation) fx.Option {
	return wiring.ProvideConfig(constructor, configSource.sectionsType, anns...)
}

// configSource is a [Config] of any store sections, as [ProvideConfig] hands it to [Module].
type configSource interface {
	// sectionsType returns the type of the app's store sections.
	sectionsType() reflect.Type

	// appSections returns the app's store sections as an instance with no entry holds them.
	appSections() []fxwiring.Section

	// entries returns each configured instance's entry, by name.
	entries() map[string]instanceEntry
}

// instanceEntry is an instance's entry in [Config]: the store it names, and its sections, cache's memory section and
// the app's store sections.
type instanceEntry struct {
	store    string
	sections []fxwiring.Section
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

// entries returns each instance's entry, with its memory section and those of S.
func (c Config[S]) entries() map[string]instanceEntry {
	out := make(map[string]instanceEntry, len(c))

	for name, ic := range c {
		memory := fxwiring.Section{Key: memoryName, Field: "Memory", Value: reflect.ValueOf(ic.Memory)}

		out[name] = instanceEntry{
			store: ic.Store,
			sections: append(
				[]fxwiring.Section{memory},
				fxwiring.SectionsOf(ic.Stores, configvalidator.KeySegment)...),
		}
	}

	return out
}

// configParams is the input of what reads the app's [Config].
type configParams struct {
	fx.In

	Config configSource `name:"cache:config::provided" optional:"true"`
}

// configuredInstances returns the instance names the keys under the cache section give, for
// [fxwiring.Wiring.CheckNames].
func configuredInstances(p configParams) []string {
	if p.Config == nil {
		return nil
	}

	return slices.Collect(maps.Keys(p.Config.entries()))
}
