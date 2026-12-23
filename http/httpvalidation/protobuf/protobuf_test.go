package protobuf_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpvalidation"
	"go.saifmahmud.name/pkg/http/httpvalidation/protobuf"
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

	got := fields(t, m)

	assert.Equal(t, []httpvalidation.FieldError{{
		Path:  path("tenantId"),
		In:    "body",
		Rule:  "string.min_len",
		Param: "3",
	}}, got)

	b, err := json.Marshal(got)

	require.NoError(t, err)
	assert.JSONEq(t, `[{"path":["tenantId"],"in":"body","rule":"string.min_len","param":"3"}]`, string(b))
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
		path   httpvalidation.Path
	}{
		"computed json name": {func(m *CreateOrderRequest) { m.TenantId = "ab" }, path("tenantId")},
		"explicit json_name": {func(m *CreateOrderRequest) { m.Display = "toolong" }, path("shownAs")},
		"list element": {
			func(m *CreateOrderRequest) { m.LineItems = []*LineItem{{Qty: 1}, {Qty: 0}} },
			path("lineItems", 1, "qty"),
		},
		"string map key": {
			func(m *CreateOrderRequest) { m.Labels = map[string]string{"env": "production"} },
			path("labels", "env"),
		},
		"dotted map key": {
			func(m *CreateOrderRequest) { m.Labels = map[string]string{"app.kubernetes.io/name": "production"} },
			path("labels", "app.kubernetes.io/name"),
		},
		"int map key": {
			func(m *CreateOrderRequest) { m.ByNumber = map[int32]*LineItem{7: {}} },
			path("byNumber", "7", "qty"),
		},
		"negative int map key": {
			func(m *CreateOrderRequest) { m.ByNumber = map[int32]*LineItem{-7: {}} },
			path("byNumber", "-7", "qty"),
		},
		"bool map key":   {func(m *CreateOrderRequest) { m.Flags = map[bool]string{true: ""} }, path("flags", "true")},
		"required oneof": {func(m *CreateOrderRequest) { m.Contact = nil }, path("contact")},
	} {
		t.Run(name, func(t *testing.T) {
			m := valid()
			tc.mutate(m)

			got := fields(t, m)

			require.Len(t, got, 1)
			assert.Equal(t, tc.path, got[0].Path)
			assert.Equal(t, "body", got[0].In)
		})
	}
}

func TestProtobufMessageRuleNamesNoField(t *testing.T) {
	m := valid()
	m.EndsAt = 0

	assert.Equal(t, []httpvalidation.FieldError{{In: "body", Rule: "order.window"}}, fields(t, m))
}

func TestProtobufCustomExpression(t *testing.T) {
	m := valid()
	m.Code = "abc"

	assert.Equal(t, []httpvalidation.FieldError{{Path: path("code"), In: "body", Rule: "code.upper"}}, fields(t, m))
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
		})
	}
}

func TestProtobufConstraintFault(t *testing.T) {
	err := newValidator(t).Validate(t.Context(), &Broken{Name: "a"})

	require.Error(t, err)

	_, failed := errors.AsType[*httpvalidation.Error](err)

	assert.False(t, failed)
}
