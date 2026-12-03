package httpvalidation_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpvalidation"
)

var _ httpvalidation.Validator = (*httpvalidation.StructValidator)(nil)

func TestStructMissingRequiredField(t *testing.T) {
	type request struct {
		Name string `json:"name" validate:"required"`
	}

	assert.Equal(t,
		[]httpvalidation.FieldError{{Field: "name", In: "body", Rule: "required"}},
		fields(t, &request{}),
	)
}

func TestStructPasses(t *testing.T) {
	type untagged struct {
		Name string `json:"name"`
	}

	type tagged struct {
		Name string `json:"name" validate:"required"`
	}

	for name, v := range map[string]any{
		"untagged struct": untagged{},
		"valid struct":    &tagged{Name: "a"},
		"map":             map[string]string{"a": "b"},
		"slice":           []tagged{{}},
		"nil":             nil,
		"nil pointer":     (*tagged)(nil),
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, newStructValidator(t).Validate(t.Context(), v))
		})
	}
}

func TestStructRequiredStructField(t *testing.T) {
	type address struct {
		City string `json:"city"`
	}

	type request struct {
		Address address `json:"address" validate:"required"`
	}

	assert.Equal(t,
		[]httpvalidation.FieldError{{Field: "address", In: "body", Rule: "required"}},
		fields(t, request{}),
	)
}

func TestStructRuleParam(t *testing.T) {
	type request struct {
		Qty  int    `json:"qty"  validate:"gte=1"`
		Name string `json:"name" validate:"required"`
	}

	assert.Equal(t, []httpvalidation.FieldError{
		{Field: "qty", In: "body", Rule: "gte", Param: "1"},
		{Field: "name", In: "body", Rule: "required"},
	}, fields(t, request{}))
}

func TestStructBindingTags(t *testing.T) {
	type request struct {
		StoreID string `param:"store_id" validate:"required"`
		Limit   int    `                 validate:"lte=100"  query:"limit"`
		Page    int    `                 validate:"lte=100"  query:"page_q"  json:"page"`
		Name    string `                 validate:"required"`
		Token   string `                 validate:"required"                                   header:"X-Token"`
		Email   string `                 validate:"required"                                                    form:"email"`
		Skipped string `                 validate:"required" query:"skipped" json:"-"`
		Omitted string `                 validate:"required" query:"omitted" json:",omitempty"`
	}

	assert.Equal(t, []httpvalidation.FieldError{
		{Field: "store_id", In: "path", Rule: "required"},
		{Field: "limit", In: "query", Rule: "lte", Param: "100"},
		{Field: "page", In: "body", Rule: "lte", Param: "100"},
		{Field: "Name", In: "body", Rule: "required"},
		{Field: "X-Token", In: "header", Rule: "required"},
		{Field: "email", In: "form", Rule: "required"},
		{Field: "skipped", In: "query", Rule: "required"},
		{Field: "omitted", In: "query", Rule: "required"},
	}, fields(t, request{Limit: 500, Page: 500}))
}

func TestStructNestedFields(t *testing.T) {
	type item struct {
		Qty int `json:"qty" validate:"gte=1"`
	}

	type filter struct {
		Limit int `query:"limit" validate:"lte=100"`
	}

	type request struct {
		Items  []item            `json:"items"  validate:"dive"`
		Labels map[string]string `json:"labels" validate:"dive,max=8"`
		Counts map[int]*item     `json:"counts" validate:"dive"`
		Filter *filter           `                                    query:"filter"`
	}

	assert.Equal(t, []httpvalidation.FieldError{
		{Field: "items[1].qty", In: "body", Rule: "gte", Param: "1"},
		{Field: "labels[env]", In: "body", Rule: "max", Param: "8"},
		{Field: "counts[7].qty", In: "body", Rule: "gte", Param: "1"},
		{Field: "filter.limit", In: "query", Rule: "lte", Param: "100"},
	}, fields(t, request{
		Items:  []item{{Qty: 1}, {Qty: 0}},
		Labels: map[string]string{"env": "production"},
		Counts: map[int]*item{7: {}},
		Filter: &filter{Limit: 500},
	}))
}

func TestStructDottedMapKey(t *testing.T) {
	type request struct {
		Labels map[string]string `json:"labels" validate:"dive,max=1"`
	}

	assert.Equal(t,
		[]httpvalidation.FieldError{{Field: "labels[a.b]", In: "body", Rule: "max", Param: "1"}},
		fields(t, request{Labels: map[string]string{"a.b": "long"}}),
	)
}

// Base is embedded in the requests below. It's exported so its fields are reachable through the embedding.
type Base struct {
	ID string `param:"id" validate:"required"`
}

// Meta is embedded with a binding tag.
type Meta struct {
	Owner string `json:"owner" validate:"required"`
}

func TestStructEmbeddedStruct(t *testing.T) {
	type request struct {
		Base
		*Meta `json:"meta"`

		Name string `json:"name" validate:"required"`
	}

	assert.Equal(t, []httpvalidation.FieldError{
		{Field: "id", In: "path", Rule: "required"},
		{Field: "meta.owner", In: "body", Rule: "required"},
		{Field: "name", In: "body", Rule: "required"},
	}, fields(t, request{Meta: &Meta{}}))
}

func TestStructNeverRevealsGoTypeNames(t *testing.T) {
	type CreateOrderRequest struct {
		Name string `json:"name" validate:"required"`
	}

	err := newStructValidator(t).Validate(t.Context(), CreateOrderRequest{})

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "CreateOrderRequest")

	_, p := writeProblem(t, err)

	assert.Equal(t, []httpvalidation.FieldError{{Field: "name", In: "body", Rule: "required"}}, p.Errors)
}
