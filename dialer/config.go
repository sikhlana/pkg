package dialer

import (
	"fmt"
	"reflect"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// dialersSection is the config key the errors about dialer's operator config name keys beneath.
const dialersSection = "dialers"

// configTag names the [Config] [ProvideConfig] provides.
const configTag = `name:"dialer:config::provided"`

// Config is dialer's operator config: an [EntryConfig] for each dialer, by its name, the keys under the app's dialers
// section. The names are the operator's, and no code declares them; only other keys of the operator's config, such as a
// client's dialer key, refer to them. S is the app's struct of backend sections, one field per backend that takes one,
// tagged with the backend's name and marked validate:"-", so a section an entry doesn't choose is never checked.
// [ProvideConfig] hands it to dialer.
type Config[S any] map[string]EntryConfig[S]

// EntryConfig is one dialer's entry: the backend it's on, and the app's backend sections, squashed beside it so each
// sits under its backend's name.
type EntryConfig[S any] struct {
	// Mode names the backend the dialer's connections go through, among those the developer listed: unset, the only one;
	// with several, it's required.
	Mode string `mapstructure:"mode"`

	// Backends holds the app's backend sections. Only the one under the backend Mode resolves to is checked, once
	// something asks for the dialer.
	Backends S `mapstructure:",squash"`
}

// ProvideConfig gives [Module] the app's [Config], which constructor returns: a func taking anything fx can supply and
// returning a Config[S], optionally followed by an error. anns are applied to constructor after ProvideConfig's own,
// for its inputs; one that tags the result fails startup with fx's error. A constructor returning anything else, a
// pointer to a Config included, or a Config whose S isn't a struct, fails startup with [ErrInvalidBuild], naming the
// type. Without ProvideConfig the app has no dialers.
func ProvideConfig(constructor any, anns ...fx.Annotation) fx.Option {
	ct := reflect.TypeOf(constructor)
	sourceType := reflect.TypeFor[configSource]()

	// The kind check refuses a pointer to a Config, whose method set holds the value methods too.
	returnsConfig := ct != nil && ct.Kind() == reflect.Func && ct.NumOut() > 0 && ct.Out(0).Kind() == reflect.Map &&
		ct.Out(0).Implements(sourceType) &&
		(ct.NumOut() == 1 || ct.NumOut() == 2 && ct.Out(1) == reflect.TypeFor[error]())

	if !returnsConfig {
		return fx.Error(fmt.Errorf("%w: dialer: config constructor is %v, not a func returning a dialer.Config, "+
			"optionally followed by an error", ErrInvalidBuild, ct))
	}

	source, _ := reflect.TypeAssert[configSource](reflect.Zero(ct.Out(0))) // ct.Out(0) implements it, as checked above.

	if st := source.sectionsType(); st.Kind() != reflect.Struct {
		return fx.Error(
			fmt.Errorf("%w: dialer: config constructor returns %v, whose backend sections %v aren't a struct",
				ErrInvalidBuild, ct.Out(0), st),
		)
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
	mode     string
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
		out[name] = entryConfig{mode: e.Mode, sections: fxwiring.SectionsOf(e.Backends, configvalidator.KeySegment)}
	}

	return out
}

// sectionProblem is what a backend's factory found wrong with its section.
type sectionProblem struct{ err error }

// Validate returns the problem, for configvalidator to put under the section's key.
func (p sectionProblem) Validate() error {
	return p.err
}

// underKey returns err, a problem with the section the dialer name holds for backend, under the keys the operator
// wrote, such as dialers.private.ssh.user. A key err names itself is kept beneath the section's.
func underKey(name, backend string, err error) error {
	return configvalidator.Validate(&map[string]map[string]map[string]sectionProblem{
		dialersSection: {name: {backend: {err: err}}},
	})
}
