package httpvalidation_test

import (
	"context"
	"strings"
	"testing"

	"github.com/go-playground/validator/v10"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// skuRule is a field rule for tag sku, passing values starting with SKU-.
func skuRule() httpvalidation.Rule {
	return httpvalidation.FieldRule("sku", func(_ context.Context, fl validator.FieldLevel) bool {
		return strings.HasPrefix(fl.Field().String(), "SKU-")
	})
}

// period is checked by periodRule.
type period struct {
	From int `json:"from"`
	To   int `json:"to"`
}

// periodRule is a struct rule for period, reporting to before from on to, and an empty period on the whole value.
func periodRule() httpvalidation.Rule {
	return httpvalidation.StructRule(period{}, func(_ context.Context, sl validator.StructLevel) {
		p := sl.Current().Interface().(period)

		switch {
		case p.From == 0 && p.To == 0:
			sl.ReportError(p, "", "", "nonempty", "")
		case p.To < p.From:
			sl.ReportError(p.To, "to", "To", "gtefield", "from")
		}
	})
}

// noopStructRule does nothing.
func noopStructRule(context.Context, validator.StructLevel) {}

// tenantKey is the context key a tenant travels under.
type tenantKey struct{}

func TestRuleCustomField(t *testing.T) {
	type request struct {
		SKU string `json:"sku" validate:"sku"`
	}

	assert.Equal(t,
		[]httpvalidation.FieldError{{Path: path("sku"), In: "body", Rule: "sku"}},
		fields(t, request{SKU: "abc"}, skuRule()),
	)
	require.NoError(t, newStructValidator(t, skuRule()).Validate(t.Context(), request{SKU: "SKU-1"}))
}

func TestRuleCustomStruct(t *testing.T) {
	type request struct {
		Period period `json:"period"`
	}

	assert.Equal(t,
		[]httpvalidation.FieldError{{Path: path("period", "to"), In: "body", Rule: "gtefield", Param: "from"}},
		fields(t, request{Period: period{From: 5, To: 1}}, periodRule()),
	)
}

// shipment holds the lines a struct rule on it reports on.
type shipment struct {
	Lines []struct {
		Qty int `json:"qty"`
	} `json:"lines"`
}

func TestRuleStructReportsBelowItsType(t *testing.T) {
	type request struct {
		Shipment shipment `json:"shipment"`
	}

	for name, tc := range map[string]struct {
		field, structField string
		want               httpvalidation.Path
	}{
		"through its Go fields":          {"lines[2].qty", "Lines[2].Qty", path("shipment", "lines", 2, "qty")},
		"past the fields it knows":       {"lines[2].qty", "", path("shipment", "lines", 2, "qty")},
		"a name it doesn't know":         {"window.ends_at", "", path("shipment", "window", "ends_at")},
		"text no path parses":            {"lines..qty", "", path("shipment", "lines..qty")},
		"a bracket the walk can't split": {"lines[x].qty", "Lines[x].Qty", path("shipment", "lines", "[x].qty")},
	} {
		t.Run(name, func(t *testing.T) {
			rule := httpvalidation.StructRule(shipment{}, func(_ context.Context, sl validator.StructLevel) {
				sl.ReportError(nil, tc.field, tc.structField, "lines", "")
			})

			assert.Equal(t,
				[]httpvalidation.FieldError{{Path: tc.want, In: "body", Rule: "lines"}},
				fields(t, request{}, rule),
			)
		})
	}
}

func TestRuleWholeValueNamesNoField(t *testing.T) {
	assert.Equal(t,
		[]httpvalidation.FieldError{{In: "body", Rule: "nonempty"}},
		fields(t, period{}, periodRule()),
	)
}

func TestRuleDuplicateTag(t *testing.T) {
	_, err := httpvalidation.NewStructValidator(skuRule(), skuRule())

	require.ErrorIs(t, err, httpvalidation.ErrDuplicateRule)
	assert.Contains(t, err.Error(), `"sku"`)
}

func TestRuleDuplicateStruct(t *testing.T) {
	for name, rules := range map[string][]httpvalidation.Rule{
		"values":      {periodRule(), httpvalidation.StructRule(period{}, noopStructRule)},
		"pointer":     {periodRule(), httpvalidation.StructRule(&period{}, noopStructRule)},
		"nil pointer": {periodRule(), httpvalidation.StructRule((*period)(nil), noopStructRule)},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := httpvalidation.NewStructValidator(rules...)

			require.ErrorIs(t, err, httpvalidation.ErrDuplicateRule)
			assert.Contains(t, err.Error(), "httpvalidation_test.period")
		})
	}
}

func TestRuleStructThroughNilPointer(t *testing.T) {
	var called bool

	rule := httpvalidation.StructRule((*period)(nil), func(context.Context, validator.StructLevel) { called = true })

	require.NoError(t, newStructValidator(t, rule).Validate(t.Context(), period{}))
	assert.True(t, called)
}

func TestRuleInvalid(t *testing.T) {
	ok := func(context.Context, validator.FieldLevel) bool { return true }

	tags := []string{
		"", "a,b", "a|b", "a.b", "a=b", "a[b]",
		"required", "omitempty", "omitzero", "omitnil", "dive", "keys", "endkeys",
		"structonly", "nostructlevel", "isdefault", "-", "0x2C", "0x7C",
	}

	for _, tag := range tags {
		t.Run("tag "+tag, func(t *testing.T) {
			var err error

			require.NotPanics(
				t,
				func() { _, err = httpvalidation.NewStructValidator(httpvalidation.FieldRule(tag, ok)) },
			)
			require.ErrorIs(t, err, httpvalidation.ErrInvalidRule)
			assert.Contains(t, err.Error(), `"`+tag+`"`)
		})
	}

	for name, rule := range map[string]httpvalidation.Rule{
		"nil field func":  httpvalidation.FieldRule("sku", nil),
		"nil struct func": httpvalidation.StructRule(period{}, nil),
		"nil struct type": httpvalidation.StructRule(nil, noopStructRule),
	} {
		t.Run(name, func(t *testing.T) {
			var err error

			require.NotPanics(t, func() { _, err = httpvalidation.NewStructValidator(rule) })
			require.ErrorIs(t, err, httpvalidation.ErrInvalidRule)
		})
	}
}

func TestRuleOverridesBuiltInTag(t *testing.T) {
	type request struct {
		Email string `json:"email" validate:"email"`
	}

	never := httpvalidation.FieldRule("email", func(context.Context, validator.FieldLevel) bool { return false })

	assert.Equal(t,
		[]httpvalidation.FieldError{{Path: path("email"), In: "body", Rule: "email"}},
		fields(t, request{Email: "a@example.com"}, never),
	)
}

// The three tags are aliases of several built-in ones in go-playground, which looks an alias up first.
func TestRuleOverridesBuiltInAlias(t *testing.T) {
	type request struct {
		Country string `json:"country" validate:"country_code"`
		EU      string `json:"eu"      validate:"eu_country_code"`
		Color   string `json:"color"   validate:"iscolor"`
	}

	answering := func(ok bool) []httpvalidation.Rule {
		var rules []httpvalidation.Rule

		for _, tag := range []string{"country_code", "eu_country_code", "iscolor"} {
			rules = append(rules, httpvalidation.FieldRule(tag, func(context.Context, validator.FieldLevel) bool {
				return ok
			}))
		}

		return rules
	}

	assert.Equal(t,
		[]httpvalidation.FieldError{
			{Path: path("country"), In: "body", Rule: "country_code"},
			{Path: path("eu"), In: "body", Rule: "eu_country_code"},
			{Path: path("color"), In: "body", Rule: "iscolor"},
		},
		fields(t, request{Country: "US", EU: "DE", Color: "#ffffff"}, answering(false)...),
		"values the built-in tags pass",
	)
	assert.NoError(t,
		newStructValidator(t, answering(true)...).Validate(t.Context(), request{Country: "x", EU: "x", Color: "x"}),
		"values the built-in tags fail",
	)
}

func TestRuleOverridingAnAliasTakesPartInATag(t *testing.T) {
	type request struct {
		Param  string  `json:"param"  validate:"country_code=EU"`
		Either string  `json:"either" validate:"country_code|eq=none"`
		After  string  `json:"after"  validate:"required,country_code"`
		Nil    *string `json:"nil"    validate:"country_code"`
	}

	// ships passes DE, and FR only for the parameter EU.
	ships := httpvalidation.FieldRule("country_code", func(_ context.Context, fl validator.FieldLevel) bool {
		return fl.Field().String() == "DE" || fl.Field().String() == "FR" && fl.Param() == "EU"
	})

	assert.Equal(t,
		[]httpvalidation.FieldError{
			{Path: path("after"), In: "body", Rule: "country_code"},
			{Path: path("nil"), In: "body", Rule: "country_code"},
		},
		fields(t, request{Param: "FR", Either: "none", After: "FR"}, ships),
	)
	assert.Equal(t,
		[]httpvalidation.FieldError{{Path: path("param"), In: "body", Rule: "country_code", Param: "EU"}},
		fields(t, request{Param: "US", Either: "DE", After: "DE", Nil: new("DE")}, ships),
	)
}

func TestRuleNilPointerField(t *testing.T) {
	type request struct {
		SKU      *string `json:"sku"      validate:"sku"`
		Optional *string `json:"optional" validate:"omitnil,sku"`
	}

	var called bool

	rule := httpvalidation.FieldRule("sku", func(context.Context, validator.FieldLevel) bool {
		called = true

		return true
	})

	assert.Equal(t,
		[]httpvalidation.FieldError{{Path: path("sku"), In: "body", Rule: "sku"}},
		fields(t, request{}, rule),
	)
	assert.False(t, called)
}

func TestRuleSeesContext(t *testing.T) {
	type request struct {
		Store string `json:"store" validate:"tenant"`
	}

	var seen any

	rule := httpvalidation.FieldRule("tenant", func(ctx context.Context, _ validator.FieldLevel) bool {
		seen = ctx.Value(tenantKey{})

		return seen == "acme"
	})

	v := newStructValidator(t, rule)

	require.NoError(t, v.Validate(context.WithValue(t.Context(), tenantKey{}, "acme"), request{}))
	assert.Equal(t, "acme", seen)

	assert.Equal(t,
		[]httpvalidation.FieldError{{Path: path("store"), In: "body", Rule: "tenant"}},
		failure(t, v.Validate(context.WithValue(t.Context(), tenantKey{}, "other"), request{})),
	)
	assert.Equal(t, "other", seen)
}

func TestRuleNilLeftOut(t *testing.T) {
	_, err := httpvalidation.NewStructValidator(nil, skuRule())

	require.NoError(t, err)
}

// rulesParams collects the rule group, as httprouter's ProviderParams does.
type rulesParams struct {
	fx.In

	Rules []httpvalidation.Rule `group:"httpvalidation:rule"`
}

func TestProvideRule(t *testing.T) {
	type request struct {
		SKU string `json:"sku" validate:"sku"`
	}

	var v *httpvalidation.StructValidator

	app := fxtest.New(t,
		httpvalidation.ProvideRule(skuRule),
		httpvalidation.ProvideRule(func() httpvalidation.Rule { return nil }),
		fx.Invoke(func(p rulesParams) error {
			var err error

			v, err = httpvalidation.NewStructValidator(p.Rules...)

			return err
		}),
	)

	app.RequireStart().RequireStop()

	require.NotNil(t, v)
	assert.Equal(t,
		[]httpvalidation.FieldError{{Path: path("sku"), In: "body", Rule: "sku"}},
		failure(t, v.Validate(t.Context(), request{SKU: "abc"})),
	)
}

func TestProvideRuleDuplicate(t *testing.T) {
	app := fx.New(
		fx.NopLogger,
		httpvalidation.ProvideRule(skuRule),
		httpvalidation.ProvideRule(skuRule),
		fx.Invoke(func(p rulesParams) error {
			_, err := httpvalidation.NewStructValidator(p.Rules...)

			return err
		}),
	)

	require.ErrorIs(t, app.Err(), httpvalidation.ErrDuplicateRule)
	assert.Contains(t, app.Err().Error(), `"sku"`)
}
