package httpvalidation_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// setFrom runs an app of opts and returns a Set of its validator group.
func setFrom(t *testing.T, opts ...fx.Option) *httpvalidation.Set {
	t.Helper()

	var s *httpvalidation.Set

	app := fxtest.New(t, append(opts, fx.Invoke(func(p validatorsParams) {
		s = httpvalidation.NewSet(p.Validators...)
	}))...)

	app.RequireStart().RequireStop()
	require.NotNil(t, s)

	return s
}

func TestModule(t *testing.T) {
	type request struct {
		SKU  string `json:"sku"  validate:"sku"`
		Name string `json:"name" validate:"required"`
	}

	s := setFrom(t, httpvalidation.Module, httpvalidation.ProvideRule(skuRule))

	assert.Equal(t,
		[]httpvalidation.FieldError{
			{Path: path("name"), In: "body", Rule: "required"},
			{Path: path("sku"), In: "body", Rule: "sku"},
		},
		failure(t, s.Validate(t.Context(), request{SKU: "abc"})),
	)
}

func TestModuleNotListed(t *testing.T) {
	require.NoError(t, setFrom(t).Validate(t.Context(), named{}))
}

func TestModuleDuplicateRule(t *testing.T) {
	app := fx.New(
		fx.NopLogger,
		httpvalidation.Module,
		httpvalidation.ProvideRule(skuRule),
		httpvalidation.ProvideRule(skuRule),
		fx.Invoke(func(validatorsParams) {}),
	)

	require.ErrorIs(t, app.Err(), httpvalidation.ErrDuplicateRule)
}
