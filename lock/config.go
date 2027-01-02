package lock

import (
	"reflect"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// lockSection is the config key the errors about lock's operator config name keys beneath.
const lockSection = "lock"

// Config is lock's operator config: the store that keeps the locks, and the app's store sections, squashed beside it so
// each sits under its store's name. S is the app's struct of them, one field per store that takes one, tagged with the
// store's name and marked validate:"-", so the section of a store that isn't picked is never checked. [ProvideConfig]
// hands it to lock.
type Config[S any] struct {
	// Store names the store that keeps the locks, among those the app lists: unset, the only one; with several, it's
	// required.
	Store string `mapstructure:"store"`

	// Stores holds the app's store sections. Only the one under the store [Config.Store] resolves to is checked, once
	// something uses the [Locker].
	Stores S `mapstructure:",squash"`
}

// ProvideConfig gives [Module] the app's [Config], which constructor returns: a func taking anything fx can supply and
// returning a Config[S], optionally followed by an error. anns are applied to constructor after ProvideConfig's own, for
// its inputs; one that tags the result fails startup with fx's error. A constructor returning anything else, such as a
// pointer to a Config or a struct that embeds one, or a Config whose S isn't a struct, fails startup with
// [ErrInvalidBuild], naming the type, and one whose inputs the app doesn't provide fails it with fx's error. Without
// ProvideConfig, the config is empty.
func ProvideConfig(constructor any, anns ...fx.Annotation) fx.Option {
	return wiring.ProvideConfig(constructor, configSource.sectionsType, anns...)
}

// configSource is a [Config] of any store sections, as [ProvideConfig] hands it to [Module].
type configSource interface {
	// sectionsType returns the type of the app's store sections.
	sectionsType() reflect.Type

	// choice returns the store the config names, and the app's store sections.
	choice() (string, []fxwiring.Section)
}

// sectionsType returns S.
func (Config[S]) sectionsType() reflect.Type {
	return reflect.TypeFor[S]()
}

// choice returns c's store and the sections of its S.
func (c Config[S]) choice() (string, []fxwiring.Section) {
	return c.Store, fxwiring.SectionsOf(c.Stores, configvalidator.KeySegment)
}
