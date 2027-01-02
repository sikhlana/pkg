package dialer

import (
	"reflect"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// dialersSection is the config key the errors about dialer's operator config name keys beneath.
const dialersSection = "dialers"

// Config is dialer's operator config: an [EntryConfig] for each dialer, by its name, the keys under the app's dialers
// section. The names are the operator's, and no code declares them; only other keys of the operator's config, such as a
// client's dialer key, refer to them. S is the app's struct of backend sections, one field per backend that takes one,
// tagged with the backend's name and marked validate:"-", so a section an entry doesn't choose is never checked.
// [ProvideConfig] hands it to dialer.
type Config[S any] map[string]EntryConfig[S]

// EntryConfig is one dialer's entry: the backend it's on, and the app's backend sections, squashed beside it so each
// sits under its backend's name.
type EntryConfig[S any] struct {
	// Backend names the backend the dialer's connections go through, among those the developer listed: unset, the only one;
	// with several, it's required.
	Backend string `mapstructure:"backend"`

	// Backends holds the app's backend sections. Only the one under the backend [EntryConfig.Backend] resolves to is
	// checked, once something asks for the dialer.
	Backends S `mapstructure:",squash"`
}

// ProvideConfig gives [Module] the app's [Config], which constructor returns: a func taking anything fx can supply and
// returning a Config[S], optionally followed by an error. anns are applied to constructor after ProvideConfig's own,
// for its inputs; one that tags the result fails startup with fx's error. A constructor returning anything else, a
// pointer to a Config included, or a Config whose S isn't a struct, fails startup with [ErrInvalidBuild], naming the
// type. Without ProvideConfig the app has no dialers.
func ProvideConfig(constructor any, anns ...fx.Annotation) fx.Option {
	return wiring.ProvideConfig(constructor, configSource.sectionsType, anns...)
}

// configSource is a [Config] of any backend sections, as [ProvideConfig] hands it to [Module].
type configSource interface {
	// sectionsType returns the type of the app's backend sections.
	sectionsType() reflect.Type

	// appSections returns the app's backend sections as an empty entry holds them.
	appSections() []fxwiring.Section

	// entries returns each dialer's entry, by name.
	entries() map[string]entryConfig
}

// entryConfig is an [EntryConfig] of any backend sections.
type entryConfig struct {
	backend  string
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

// entries returns each dialer's entry, with the sections of its S.
func (c Config[S]) entries() map[string]entryConfig {
	out := make(map[string]entryConfig, len(c))

	for name, e := range c {
		out[name] = entryConfig{
			backend:  e.Backend,
			sections: fxwiring.SectionsOf(e.Backends, configvalidator.KeySegment),
		}
	}

	return out
}
