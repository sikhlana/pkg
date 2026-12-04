package httpvalidation

import (
	"context"
	"reflect"

	"go.uber.org/fx"
)

// Validator validates the values it supports, so validators plugged in for the whole app never meet a value meant
// for another. It returns an *Error for a value the client got wrong, and any other error for a fault of its own,
// such as a constraint that can't be evaluated, which renders as a 500.
type Validator interface {
	// Supports reports whether the validator checks v. A Set runs Validate only on values it supports.
	Supports(v any) bool

	// Validate validates v, handing ctx to the rules it runs.
	Validate(ctx context.Context, v any) error
}

// ValidatorGroup is the fx group tag validators are plugged in through. httprouter collects it, so a validator in it
// reaches every router in the app. ProvideValidator registers into it.
const ValidatorGroup = `group:"httpvalidation:validator"`

// ProvideValidator plugs the validator constructor builds from the graph into ValidatorGroup. constructor can take
// any parameters fx can supply, and returns any type that implements Validator, optionally followed by an error. A
// constructor that returns a nil Validator plugs in nothing.
func ProvideValidator(constructor any) fx.Option {
	return fx.Provide(fx.Annotate(constructor, fx.As(new(Validator)), fx.ResultTags(ValidatorGroup)))
}

// isNil reports whether v is nil, or a nil pointer, func, map, slice or channel behind the interface.
func isNil(v any) bool {
	if v == nil {
		return true
	}

	rv := reflect.ValueOf(v)

	switch rv.Kind() { //nolint:exhaustive // Only kinds that can be nil are checked; the rest never are.
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return rv.IsNil()
	default:
		return false
	}
}
