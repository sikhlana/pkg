package httpaccesslog

import "go.saifmahmud.name/pkg/config/configvalidator"

// Spec is what an access log is built from: the operator's [Config] and the developer's [Settings]. A
// [ProvideMiddleware] constructor returns one, and a [Provider] takes one.
type Spec struct {
	// Config is the operator's settings, validated where they're loaded and again by the Provider.
	Config Config

	// Settings is the developer's settings, checked by the Provider. The zero Settings shows no value.
	Settings
}

// Settings is an access log's developer settings: the same in every environment, so they're code, not operator config.
type Settings struct {
	// Show lists the names whose values are safe to log as they are, path values and query values alike, matched
	// exactly. List a name here only when its value is safe on every route of the server, and the rest with [Show],
	// for the routes they're safe on. Any other value is logged as ***. "*" isn't everything: it's the name of a mounted
	// path's remainder, which can hold a token.
	Show []string `validate:"dive,required"`
}

// check returns the problems of s's Settings, each under its field path, such as Settings.Show[0].
func (s *Spec) check() error {
	return configvalidator.ValidateField(s, &s.Settings)
}
