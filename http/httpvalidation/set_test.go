package httpvalidation_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/sikhlana/pkg/http/httpvalidation"
)

var _ httpvalidation.Validator = (*httpvalidation.Set)(nil)

// errConstraint is a validator's own fault.
var errConstraint = errors.New("constraint can't be evaluated")

// named has a required name.
type named struct {
	Name string `json:"name" validate:"required"`
}

// newSet builds a Set, failing the test on an error.
func newSet(t *testing.T, rules []httpvalidation.Rule, validators ...httpvalidation.Validator) *httpvalidation.Set {
	t.Helper()

	s, err := httpvalidation.NewSet(rules, validators...)
	require.NoError(t, err)

	return s
}

func TestSetStructValidatorFirst(t *testing.T) {
	var called bool

	plugged := funcValidator(func(context.Context, any) error {
		called = true

		return nil
	})

	assert.Equal(t,
		[]httpvalidation.FieldError{{Field: "name", In: "body", Rule: "required"}},
		failure(t, newSet(t, nil, plugged, failing("plugged")).Validate(t.Context(), named{})),
	)
	assert.False(t, called)
}

func TestSetPluggedInValidators(t *testing.T) {
	var after bool

	last := funcValidator(func(context.Context, any) error {
		after = true

		return nil
	})

	s := newSet(t, nil, nil, (*ptrValidator)(nil), failing("first"), failing("second"), last)

	assert.Equal(t,
		[]httpvalidation.FieldError{{In: "body", Rule: "first"}},
		failure(t, s.Validate(t.Context(), named{Name: "a"})),
	)
	assert.False(t, after)
}

func TestSetPasses(t *testing.T) {
	require.NoError(t, newSet(t, nil, &ptrValidator{}).Validate(t.Context(), named{Name: "a"}))
}

func TestSetValidatorFault(t *testing.T) {
	broken := funcValidator(func(context.Context, any) error { return errConstraint })

	err := newSet(t, nil, broken).Validate(t.Context(), named{Name: "a"})

	require.ErrorIs(t, err, errConstraint)

	_, isFailure := errors.AsType[*httpvalidation.Error](err)

	assert.False(t, isFailure)

	rec, p := writeProblem(t, err)

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, http.StatusInternalServerError, p.Status)
}

func TestSetPassesContext(t *testing.T) {
	var seen any

	plugged := funcValidator(func(ctx context.Context, _ any) error {
		seen = ctx.Value(tenantKey{})

		return nil
	})

	ctx := context.WithValue(t.Context(), tenantKey{}, "acme")

	require.NoError(t, newSet(t, nil, plugged).Validate(ctx, named{Name: "a"}))
	assert.Equal(t, "acme", seen)
}

func TestSetRules(t *testing.T) {
	type request struct {
		SKU string `json:"sku" validate:"sku"`
	}

	assert.Equal(t,
		[]httpvalidation.FieldError{{Field: "sku", In: "body", Rule: "sku"}},
		failure(t, newSet(t, []httpvalidation.Rule{skuRule()}).Validate(t.Context(), request{})),
	)

	_, err := httpvalidation.NewSet([]httpvalidation.Rule{skuRule(), skuRule()})

	require.ErrorIs(t, err, httpvalidation.ErrDuplicateRule)
}

// validatorsParams collects the validator group, as httprouter's ProviderParams does.
type validatorsParams struct {
	fx.In

	Validators []httpvalidation.Validator `group:"httpvalidation:validator"`
}

func TestProvideValidator(t *testing.T) {
	var s *httpvalidation.Set

	app := fxtest.New(t,
		httpvalidation.ProvideValidator(func() httpvalidation.Validator { return failing("plugged") }),
		httpvalidation.ProvideValidator(func() httpvalidation.Validator { return nil }),
		httpvalidation.ProvideValidator(func() *ptrValidator { return nil }),
		fx.Invoke(func(p validatorsParams) error {
			var err error

			s, err = httpvalidation.NewSet(nil, p.Validators...)

			return err
		}),
	)

	app.RequireStart().RequireStop()

	require.NotNil(t, s)
	assert.Equal(t,
		[]httpvalidation.FieldError{{In: "body", Rule: "plugged"}},
		failure(t, s.Validate(t.Context(), named{Name: "a"})),
	)
}
