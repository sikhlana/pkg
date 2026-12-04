package httpvalidation

import "go.uber.org/fx"

// Module plugs a StructValidator into ValidatorGroup, built from the rules in RuleGroup, for every router in the app.
// List it once. An app that doesn't list it checks no validate tags at all.
var Module = fx.Module("httpvalidation",
	ProvideValidator(newStructValidator),
)

// structValidatorParams is what Module builds the StructValidator from.
type structValidatorParams struct {
	fx.In

	Rules []Rule `group:"httpvalidation:rule"`
}

// newStructValidator builds the StructValidator from p's rules, failing as NewStructValidator does.
func newStructValidator(p structValidatorParams) (*StructValidator, error) {
	return NewStructValidator(p.Rules...)
}
