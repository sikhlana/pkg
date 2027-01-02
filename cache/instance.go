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

// configTag names the [Config] [ProvideConfig] provides.
const configTag = `name:"cache:config::provided"`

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

// ProvideConfig gives [Module] the app's [Config], which constructor returns: a func taking anything fx can supply and
// returning a Config[S], optionally followed by an error. Each instance's store is handed its section from the field of
// S tagged with the store's name, in one pass at startup. anns are applied to constructor after ProvideConfig's own,
// for its inputs; one that converts or tags the result fails startup with fx's error. A constructor returning anything
// else, a pointer to a Config included, or a Config whose S isn't a struct, fails startup with [ErrInvalidBuild],
// naming the type, and one whose inputs the app doesn't provide fails it with fx's error. Without ProvideConfig, every
// instance's entry is empty.
func ProvideConfig(constructor any, anns ...fx.Annotation) fx.Option {
	ct := reflect.TypeOf(constructor)
	sourceType := reflect.TypeFor[configSource]()

	// The kind check refuses a pointer to a Config, whose method set holds the value methods too.
	returnsConfig := ct != nil && ct.Kind() == reflect.Func && ct.NumOut() > 0 && ct.Out(0).Kind() == reflect.Map &&
		ct.Out(0).
			Implements(sourceType) &&
		(ct.NumOut() == 1 || ct.NumOut() == 2 && ct.Out(1) == reflect.TypeFor[error]())

	if !returnsConfig {
		return fx.Error(fmt.Errorf("%w: cache: config constructor is %v, not a func returning a cache.Config, "+
			"optionally followed by an error", ErrInvalidBuild, ct))
	}

	source, _ := reflect.TypeAssert[configSource](reflect.Zero(ct.Out(0))) // ct.Out(0) implements it, as checked above.

	if st := source.storesType(); st.Kind() != reflect.Struct {
		return fx.Error(fmt.Errorf("%w: cache: config constructor returns %v, whose store sections %v aren't a struct",
			ErrInvalidBuild, ct.Out(0), st))
	}

	return fx.Options(
		fx.Provide(fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(configSource)), fx.ResultTags(configTag)}, anns...)...,
		)),
		// Module takes the Config as an optional input, and fx takes one whose constructor can't be called, for want of
		// its own inputs, as one that was never given. Asking for it here fails startup instead.
		fx.Invoke(fx.Annotate(func(configSource) {}, fx.ParamTags(configTag))),
	)
}

// configSource is a [Config] of any store sections, as [ProvideConfig] hands it to [Module].
type configSource interface {
	// storesType returns the type of the app's store sections.
	storesType() reflect.Type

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

// storesType returns S.
func (Config[S]) storesType() reflect.Type {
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
