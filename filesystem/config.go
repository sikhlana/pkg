package filesystem

import (
	"maps"
	"reflect"
	"slices"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// filesystemSection is the config key the errors about filesystem's operator config name keys beneath.
const filesystemSection = "filesystem"

// Config is filesystem's operator config: each declared disk's [DiskConfig], by the disk's name, the keys under the
// app's filesystem section. S is the app's struct of driver sections, one field per driver the app lists besides local,
// tagged with the driver's name and marked validate:"-", so a section a disk doesn't choose is never checked. A key
// naming no declared disk fails startup with [ErrUndeclared]; a declared disk with no entry behaves as one whose entry
// is empty. [ProvideConfig] hands it to filesystem.
type Config[S any] map[string]DiskConfig[S]

// DiskConfig is one disk's entry: the driver it's on, the local driver's section, and the app's driver sections, squashed
// beside them so each sits under its driver's name.
type DiskConfig[S any] struct {
	// Driver names the driver the disk is on, among those the developer listed: unset, the only one; with several, it's
	// required.
	Driver string `mapstructure:"driver"`

	// Local is the disk's section for the local driver, checked once something asks for the disk if it resolves to local.
	Local LocalConfig `mapstructure:"local" validate:"-"`

	// Drivers holds the app's driver sections. Only the one under the driver the disk resolves to is checked, once
	// something asks for the disk.
	Drivers S `mapstructure:",squash"`
}

// ProvideConfig gives [Module] the app's [Config], which constructor returns: a func taking anything fx can supply and
// returning a Config[S], optionally followed by an error. anns are applied to constructor after ProvideConfig's own, for
// its inputs; one that tags the result fails startup with fx's error. A constructor returning anything else, a pointer to
// a Config included, or a Config whose S isn't a struct, fails startup with [ErrInvalidBuild], naming the type, and one
// whose inputs the app doesn't provide fails it with fx's error. Without ProvideConfig, every disk's entry is empty.
func ProvideConfig(constructor any, anns ...fx.Annotation) fx.Option {
	return wiring.ProvideConfig(constructor, configSource.sectionsType, anns...)
}

// configSource is a [Config] of any driver sections, as [ProvideConfig] hands it to [Module].
type configSource interface {
	// sectionsType returns the type of the app's driver sections.
	sectionsType() reflect.Type

	// appSections returns the app's driver sections as an empty entry holds them.
	appSections() []fxwiring.Section

	// entries returns each configured disk's entry, by name.
	entries() map[string]diskEntry
}

// diskEntry is a [DiskConfig] of any driver sections: the driver it names, and its sections, local's and the app's.
type diskEntry struct {
	driver   string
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

// entries returns each configured disk's entry, with its local section and those of its S.
func (c Config[S]) entries() map[string]diskEntry {
	out := make(map[string]diskEntry, len(c))

	for name, dc := range c {
		local := fxwiring.Section{Key: localName, Field: "Local", Value: reflect.ValueOf(dc.Local)}

		out[name] = diskEntry{
			driver: dc.Driver,
			sections: append(
				[]fxwiring.Section{local},
				fxwiring.SectionsOf(dc.Drivers, configvalidator.KeySegment)...),
		}
	}

	return out
}

// configParams is the input of what reads the app's [Config].
type configParams struct {
	fx.In

	Config configSource `name:"filesystem:config::provided" optional:"true"`
}

// configuredDisks returns the disk names the keys under the filesystem section give, for [fxwiring.Wiring.CheckNames].
func configuredDisks(p configParams) []string {
	if p.Config == nil {
		return nil
	}

	return slices.Collect(maps.Keys(p.Config.entries()))
}
