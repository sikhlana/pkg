package broadcast

import (
	"reflect"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// broadcastSection is the config key the errors about broadcast's operator config name keys beneath.
const broadcastSection = "broadcast"

// Config is broadcast's operator config: the backend that carries broadcasts, and the app's backend sections, squashed
// beside it so each sits under its backend's name. S is the app's struct of them, one field per backend that takes one,
// tagged with the backend's name and marked validate:"-", so the section of a backend that isn't picked is never
// checked. [ProvideConfig] hands it to broadcast.
type Config[S any] struct {
	// Backend names the backend that carries broadcasts, among those the app lists: unset, the only one; with several,
	// it's required.
	Backend string `mapstructure:"backend"`

	// Backends holds the app's backend sections. Only the one under the backend [Config.Backend] resolves to is checked,
	// once something uses the [Broadcaster] or the [Receiver].
	Backends S `mapstructure:",squash"`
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

// configSource is a [Config] of any backend sections, as [ProvideConfig] hands it to [Module].
type configSource interface {
	// sectionsType returns the type of the app's backend sections.
	sectionsType() reflect.Type

	// choice returns the backend the config names, and the app's backend sections.
	choice() (string, []fxwiring.Section)
}

// sectionsType returns S.
func (Config[S]) sectionsType() reflect.Type {
	return reflect.TypeFor[S]()
}

// choice returns c's backend and the sections of its S.
func (c Config[S]) choice() (string, []fxwiring.Section) {
	return c.Backend, fxwiring.SectionsOf(c.Backends, configvalidator.KeySegment)
}
