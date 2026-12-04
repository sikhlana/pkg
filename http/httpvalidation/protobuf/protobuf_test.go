package protobuf_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpvalidation"
	"github.com/sikhlana/pkg/http/httpvalidation/protobuf"
)

var _ httpvalidation.Validator = (*protobuf.Validator)(nil)

func TestProtobufPasses(t *testing.T) {
	type plain struct {
		Name string `validate:"required"`
	}

	v := newValidator(t)

	require.NoError(t, v.Validate(t.Context(), valid()))
	require.NoError(t, v.Validate(t.Context(), plain{}))
	require.NoError(t, v.Validate(t.Context(), nil))
}

func TestProtobufSupports(t *testing.T) {
	type plain struct {
		Name string `validate:"required"`
	}

	v := newValidator(t)

	assert.True(t, v.Supports(valid()))
	assert.False(t, v.Supports(plain{}))
	assert.False(t, v.Supports(&plain{}))
	assert.False(t, v.Supports(nil))
}

func TestProtobufViolatedConstraint(t *testing.T) {
	m := valid()
	m.TenantId = "ab"

	assert.Equal(t, []httpvalidation.FieldError{{
		Field:   "tenantId",
		In:      "body",
		Rule:    "string.min_len",
		Param:   "3",
		Message: "must be at least 3 characters",
	}}, fields(t, m))
}

func TestProtobufNotPluggedIn(t *testing.T) {
	m := valid()
	m.TenantId = "ab"

	structs, err := httpvalidation.NewStructValidator()

	require.NoError(t, err)
	require.NoError(t, httpvalidation.NewSet(structs).Validate(t.Context(), m))

	_, failed := errors.AsType[*httpvalidation.Error](
		httpvalidation.NewSet(structs, newValidator(t)).Validate(t.Context(), m),
	)

	assert.True(t, failed)
}

func TestProtobufFieldNames(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(*CreateOrderRequest)
		field  string
	}{
		"explicit json_name": {func(m *CreateOrderRequest) { m.Display = "toolong" }, "shownAs"},
		"list element": {
			func(m *CreateOrderRequest) { m.LineItems = []*LineItem{{Qty: 1}, {Qty: 0}} },
			"lineItems[1].qty",
		},
		"string map key": {func(m *CreateOrderRequest) { m.Labels = map[string]string{"env": "production"} }, "labels[env]"},
		"int map key": {
			func(m *CreateOrderRequest) { m.ByNumber = map[int32]*LineItem{7: {}} },
			"byNumber[7].qty",
		},
		"bool map key":   {func(m *CreateOrderRequest) { m.Flags = map[bool]string{true: ""} }, "flags[true]"},
		"required oneof": {func(m *CreateOrderRequest) { m.Contact = nil }, "contact"},
	} {
		t.Run(name, func(t *testing.T) {
			m := valid()
			tc.mutate(m)

			got := fields(t, m)

			require.Len(t, got, 1)
			assert.Equal(t, tc.field, got[0].Field)
			assert.Equal(t, "body", got[0].In)
		})
	}
}

func TestProtobufMessageRuleNamesNoField(t *testing.T) {
	m := valid()
	m.EndsAt = 0

	assert.Equal(t, []httpvalidation.FieldError{{
		In:      "body",
		Rule:    "order.window",
		Message: "ends_at must be after starts_at",
	}}, fields(t, m))
}

func TestProtobufCustomExpression(t *testing.T) {
	m := valid()
	m.Code = "abc"

	assert.Equal(t, []httpvalidation.FieldError{{
		Field:   "code",
		In:      "body",
		Rule:    "code.upper",
		Message: "code must be upper case",
	}}, fields(t, m))
}

func TestProtobufParams(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(*CreateOrderRequest)
		rule   string
		param  string
	}{
		"list value":        {func(m *CreateOrderRequest) { m.Status = "lost" }, "string.in", ""},
		"float value":       {func(m *CreateOrderRequest) { m.Ratio = 2 }, "double.lte", "1.5"},
		"bool value":        {func(m *CreateOrderRequest) { m.Accepted = false }, "bool.const", "true"},
		"uint value":        {func(m *CreateOrderRequest) { m.Count = 11 }, "uint64.lte", "10"},
		"required flag":     {func(m *CreateOrderRequest) { m.Owner = "" }, "required", ""},
		"email flag":        {func(m *CreateOrderRequest) { m.ContactEmail = "ops" }, "string.email", ""},
		"defined_only flag": {func(m *CreateOrderRequest) { m.Priority = 7 }, "enum.defined_only", ""},
	} {
		t.Run(name, func(t *testing.T) {
			m := valid()
			tc.mutate(m)

			got := fields(t, m)

			require.Len(t, got, 1)
			assert.Equal(t, tc.rule, got[0].Rule)
			assert.Equal(t, tc.param, got[0].Param)
			assert.NotEmpty(t, got[0].Message)
		})
	}
}

func TestProtobufConstraintFault(t *testing.T) {
	err := newValidator(t).Validate(t.Context(), &Broken{Name: "a"})

	require.Error(t, err)

	_, failed := errors.AsType[*httpvalidation.Error](err)

	assert.False(t, failed)
}
