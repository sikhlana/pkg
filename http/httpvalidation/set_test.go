package httpvalidation_test

import (
	"context"
	"errors"
	"math/rand/v2"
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

func TestSetRunsEverySupportingValidator(t *testing.T) {
	var asked bool

	s := httpvalidation.NewSet(
		newStructValidator(t),
		failing("plugged", "id"),
		declining{called: &asked},
	)

	assert.Equal(t,
		[]httpvalidation.FieldError{
			{Field: "id", In: "body", Rule: "plugged"},
			{Field: "name", In: "body", Rule: "required"},
		},
		failure(t, s.Validate(t.Context(), named{})),
	)
	assert.False(t, asked, "a validator that doesn't support the value isn't run")
}

func TestSetNothingListed(t *testing.T) {
	require.NoError(t, httpvalidation.NewSet().Validate(t.Context(), named{}))
}

func TestSetLeavesOutNil(t *testing.T) {
	s := httpvalidation.NewSet(nil, (*ptrValidator)(nil), failing("plugged"))

	assert.Equal(t,
		[]httpvalidation.FieldError{{In: "body", Rule: "plugged"}},
		failure(t, s.Validate(t.Context(), named{Name: "a"})),
	)
}

func TestSetMergesInFieldOrder(t *testing.T) {
	validators := []httpvalidation.Validator{
		newStructValidator(t),
		failing("plugged", "id", "items[0].qty"),
		failing("whole"),
		failing("another", "id"),
	}

	want := []httpvalidation.FieldError{
		{In: "body", Rule: "whole"},
		{Field: "id", In: "body", Rule: "another"},
		{Field: "id", In: "body", Rule: "plugged"},
		{Field: "items[0].qty", In: "body", Rule: "plugged"},
		{Field: "name", In: "body", Rule: "required"},
	}

	for range 20 {
		rand.Shuffle(len(validators), func(i, j int) { validators[i], validators[j] = validators[j], validators[i] })

		assert.Equal(t, want, failure(t, httpvalidation.NewSet(validators...).Validate(t.Context(), named{})))
	}
}

func TestSetPasses(t *testing.T) {
	require.NoError(
		t,
		httpvalidation.NewSet(newStructValidator(t), &ptrValidator{}).Validate(t.Context(), named{Name: "a"}),
	)
}

func TestSetValidatorFault(t *testing.T) {
	broken := funcValidator(func(context.Context, any) error { return errConstraint })

	for name, validators := range map[string][]httpvalidation.Validator{
		"alone":            {broken},
		"before a failure": {broken, newStructValidator(t)},
		"after a failure":  {newStructValidator(t), broken},
	} {
		t.Run(name, func(t *testing.T) {
			err := httpvalidation.NewSet(validators...).Validate(t.Context(), named{})

			require.ErrorIs(t, err, errConstraint)

			_, isFailure := errors.AsType[*httpvalidation.Error](err)

			assert.False(t, isFailure)

			rec, p := writeProblem(t, err)

			assert.Equal(t, http.StatusInternalServerError, rec.Code)
			assert.Equal(t, http.StatusInternalServerError, p.Status)
		})
	}
}

func TestSetPassesContext(t *testing.T) {
	var seen any

	plugged := funcValidator(func(ctx context.Context, _ any) error {
		seen = ctx.Value(tenantKey{})

		return nil
	})

	ctx := context.WithValue(t.Context(), tenantKey{}, "acme")

	require.NoError(t, httpvalidation.NewSet(plugged).Validate(ctx, named{Name: "a"}))
	assert.Equal(t, "acme", seen)
}

func TestSetSupportsEverything(t *testing.T) {
	assert.True(t, httpvalidation.NewSet().Supports(42))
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
		fx.Invoke(func(p validatorsParams) {
			s = httpvalidation.NewSet(p.Validators...)
		}),
	)

	app.RequireStart().RequireStop()

	require.NotNil(t, s)
	assert.Equal(t,
		[]httpvalidation.FieldError{{In: "body", Rule: "plugged"}},
		failure(t, s.Validate(t.Context(), named{Name: "a"})),
	)
}
