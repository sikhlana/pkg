package protobuf_test

import (
	"context"
	"testing"

	"github.com/go-playground/validator/v10"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/sikhlana/pkg/http/httpvalidation"
	"github.com/sikhlana/pkg/http/httpvalidation/protobuf"
)

// validatorsParams collects the validator group, as httprouter's ProviderParams does.
type validatorsParams struct {
	fx.In

	Validators []httpvalidation.Validator `group:"httpvalidation:validator"`
}

func TestModule(t *testing.T) {
	var got []httpvalidation.Validator

	app := fxtest.New(t,
		protobuf.Module,
		fx.Invoke(func(p validatorsParams) {
			got = p.Validators
		}),
	)

	app.RequireStart().RequireStop()

	require.Len(t, got, 1)
	assert.IsType(t, &protobuf.Validator{}, got[0])
}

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

func TestModuleBesideCore(t *testing.T) {
	m := valid()
	m.TenantId = "ab"

	t.Run("a proto message skips the struct validator", func(t *testing.T) {
		s := setFrom(t, httpvalidation.Module, protobuf.Module)

		assert.Equal(t, []httpvalidation.FieldError{{
			Field:   "tenantId",
			In:      "body",
			Rule:    "string.min_len",
			Param:   "3",
			Message: "must be at least 3 characters",
		}}, failure(t, s.Validate(t.Context(), m)))
	})

	t.Run("two validators own one value", func(t *testing.T) {
		rule := httpvalidation.StructRule(&CreateOrderRequest{}, func(_ context.Context, sl validator.StructLevel) {
			sl.ReportError(nil, "owner", "Owner", "owner.team", "")
		})

		s := setFrom(t,
			httpvalidation.Module,
			protobuf.Module,
			httpvalidation.ProvideRule(func() httpvalidation.Rule { return rule }),
		)

		assert.Equal(t, []httpvalidation.FieldError{
			{Field: "owner", In: "body", Rule: "owner.team"},
			{
				Field:   "tenantId",
				In:      "body",
				Rule:    "string.min_len",
				Param:   "3",
				Message: "must be at least 3 characters",
			},
		}, failure(t, s.Validate(t.Context(), m)))
	})
}
