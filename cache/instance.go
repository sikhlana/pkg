package cache

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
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
// naming the type. Without ProvideConfig, every instance's entry is empty.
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

	return fx.Provide(fx.Annotate(
		constructor,
		append([]fx.Annotation{fx.As(new(configSource)), fx.ResultTags(configTag)}, anns...)...,
	))
}

// configSource is a [Config] of any store sections, as [ProvideConfig] hands it to [Module].
type configSource interface {
	// storesType returns the type of the app's store sections.
	storesType() reflect.Type

	// entries returns each configured instance's entry, by name.
	entries() map[string]instanceEntry
}

// instanceEntry is an instance's entry in [Config]: the store it names, and its section for each store, by the store's
// name: cache's memory section and each field of the app's store sections.
type instanceEntry struct {
	store    string
	sections map[string]reflect.Value
}

// sectionField is a field of the app's store sections: the store its key names, the field's Go name, and its index
// and type.
type sectionField struct {
	store string
	name  string
	index []int
	typ   reflect.Type
}

// storesType returns S.
func (Config[S]) storesType() reflect.Type {
	return reflect.TypeFor[S]()
}

// entries returns each instance's entry, with a section per field of S under the field's key.
func (c Config[S]) entries() map[string]instanceEntry {
	fields := storeFields(reflect.TypeFor[S]())
	out := make(map[string]instanceEntry, len(c))

	for name, ic := range c {
		e := instanceEntry{store: ic.Store, sections: map[string]reflect.Value{memoryName: reflect.ValueOf(ic.Memory)}}
		stores := reflect.ValueOf(ic.Stores)

		for _, f := range fields {
			e.sections[f.store] = stores.FieldByIndex(f.index)
		}

		out[name] = e
	}

	return out
}

// storeFields returns the fields of st, the app's store sections, each under its config key, as configvalidator names
// it, walking into squashed structs, whose fields mapstructure decodes at st's level. A field's name is its Go path,
// such as Shared.Redis.
func storeFields(st reflect.Type) []sectionField {
	return appendStoreFields(nil, st, nil, "")
}

// appendStoreFields appends to fields those of st, which sits at index and Go path prefix within the app's store
// sections.
func appendStoreFields(fields []sectionField, st reflect.Type, index []int, prefix string) []sectionField {
	for f := range st.Fields() {
		key, ok := configvalidator.KeySegment(f)

		if !ok {
			continue
		}

		at := append(slices.Clone(index), f.Index...)
		name := prefix + f.Name

		if key == "" {
			if f.Type.Kind() == reflect.Struct {
				fields = appendStoreFields(fields, f.Type, at, name+".")
			}

			continue
		}

		// mapstructure matches a key to a field ignoring case, and store names are lowercase, so a field untagged or
		// tagged in another case is still its store's section.
		fields = append(fields, sectionField{store: strings.ToLower(key), name: name, index: at, typ: f.Type})
	}

	return fields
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
