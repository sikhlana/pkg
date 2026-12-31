package httpvalidation_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/structpb"

	"go.saifmahmud.name/pkg/http/httpvalidation"
)

var _ httpvalidation.Validator = (*httpvalidation.StructValidator)(nil)

func TestStructMissingRequiredField(t *testing.T) {
	type request struct {
		Name string `json:"name" validate:"required"`
	}

	assert.Equal(t,
		[]httpvalidation.FieldError{{Path: path("name"), In: "body", Rule: "required"}},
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
		[]httpvalidation.FieldError{{Path: path("address"), In: "body", Rule: "required"}},
		fields(t, request{}),
	)
}

func TestStructRuleParam(t *testing.T) {
	type request struct {
		Qty  int    `json:"qty"  validate:"gte=1"`
		Name string `json:"name" validate:"required"`
	}

	assert.Equal(t, []httpvalidation.FieldError{
		{Path: path("qty"), In: "body", Rule: "gte", Param: "1"},
		{Path: path("name"), In: "body", Rule: "required"},
	}, fields(t, request{}))
}

// TestStructOrGroup checks an entry for a value every alternative of a rule refuses names each with its parameter in the
// rule, and gives none of them as the param.
func TestStructOrGroup(t *testing.T) {
	type request struct {
		Qty  int    `json:"qty"  validate:"eq=0|min=8"`
		Host string `json:"host" validate:"min=20|ip"`
	}

	assert.Equal(t, []httpvalidation.FieldError{
		{Path: path("qty"), In: "body", Rule: "eq=0|min=8"},
		{Path: path("host"), In: "body", Rule: "min=20|ip"},
	}, fields(t, request{Qty: 3, Host: "db"}))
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
		{Path: path("store_id"), In: "path", Rule: "required"},
		{Path: path("limit"), In: "query", Rule: "lte", Param: "100"},
		{Path: path("page"), In: "body", Rule: "lte", Param: "100"},
		{Path: path("Name"), In: "body", Rule: "required"},
		{Path: path("X-Token"), In: "header", Rule: "required"},
		{Path: path("email"), In: "form", Rule: "required"},
		{Path: path("skipped"), In: "query", Rule: "required"},
		{Path: path("omitted"), In: "query", Rule: "required"},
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
		Slots  map[int]string    `json:"slots"  validate:"dive,max=8"`
		Counts map[int]*item     `json:"counts" validate:"dive"`
		Grid   [2][]item         `json:"grid"   validate:"dive,dive"`
		Filter *filter           `                                    query:"filter"`
	}

	assert.Equal(t, []httpvalidation.FieldError{
		{Path: path("items", 1, "qty"), In: "body", Rule: "gte", Param: "1"},
		{Path: path("labels", "env"), In: "body", Rule: "max", Param: "8"},
		{Path: path("slots", "3"), In: "body", Rule: "max", Param: "8"},
		{Path: path("counts", "7", "qty"), In: "body", Rule: "gte", Param: "1"},
		{Path: path("grid", 1, 0, "qty"), In: "body", Rule: "gte", Param: "1"},
		{Path: path("filter", "limit"), In: "query", Rule: "lte", Param: "100"},
	}, fields(t, request{
		Items:  []item{{Qty: 1}, {Qty: 0}},
		Labels: map[string]string{"env": "production"},
		Slots:  map[int]string{3: "production"},
		Counts: map[int]*item{7: {}},
		Grid:   [2][]item{{{Qty: 1}}, {{Qty: 0}}},
		Filter: &filter{Limit: 500},
	}))
}

func TestStructBindingNameHoldingBracketOrDot(t *testing.T) {
	type inner struct {
		X string `json:"x" validate:"required"`
	}

	type request struct {
		Filter string `query:"filter[status]" validate:"required"`
		IDs    []int  `query:"ids[]"          validate:"dive,gte=1"`
		A      inner  `                                             json:"a.b"`
	}

	assert.Equal(t, []httpvalidation.FieldError{
		{Path: path("filter[status]"), In: "query", Rule: "required"},
		{Path: path("ids[]", 1), In: "query", Rule: "gte", Param: "1"},
		{Path: path("a.b", "x"), In: "body", Rule: "required"},
	}, fields(t, request{IDs: []int{1, 0}}))
}

func TestStructMapKeys(t *testing.T) {
	type item struct {
		Qty int `json:"qty" validate:"gte=1"`
	}

	type request struct {
		Labels map[string]string `json:"labels" validate:"dive,max=1"`
		Items  map[string]item   `json:"items"  validate:"dive"`
	}

	for _, key := range []string{"app.kubernetes.io/name", "a]b", "a[b", "[x]", "a.b[c]", ""} {
		t.Run(key, func(t *testing.T) {
			assert.Equal(t,
				[]httpvalidation.FieldError{{Path: path("labels", key), In: "body", Rule: "max", Param: "1"}},
				fields(t, request{Labels: map[string]string{key: "long"}}),
			)
			assert.Equal(t,
				[]httpvalidation.FieldError{{Path: path("items", key, "qty"), In: "body", Rule: "gte", Param: "1"}},
				fields(t, request{Items: map[string]item{key: {}}}),
			)
		})
	}
}

func TestStructAnonymousType(t *testing.T) {
	assert.Equal(t,
		[]httpvalidation.FieldError{{Path: path("items", 0, "qty"), In: "body", Rule: "gte", Param: "1"}},
		fields(t, &struct {
			Items []struct {
				Qty int `json:"qty" validate:"gte=1"`
			} `json:"items" validate:"dive"`
		}{Items: make([]struct {
			Qty int `json:"qty" validate:"gte=1"`
		}, 1)}),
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
		{Path: path("id"), In: "path", Rule: "required"},
		{Path: path("meta", "owner"), In: "body", Rule: "required"},
		{Path: path("name"), In: "body", Rule: "required"},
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

	assert.Equal(t, []httpvalidation.FieldError{{Path: path("name"), In: "body", Rule: "required"}}, p.Errors)
}

// tree is a map of itself.
type tree map[string]tree

// nest is a slice of itself.
type nest []nest

// grid is an array of slices of itself.
type grid [2][]grid

// rows and cells refer to each other.
type (
	rows  []cells
	cells map[string]rows
)

// folder has a field whose type is a map of itself before a tagged one.
type folder struct {
	Tree tree   `json:"tree"`
	Name string `json:"name" validate:"required"`
}

func TestStructSupports(t *testing.T) {
	type tagged struct {
		Name string `validate:"required"`
	}

	type untagged struct {
		Name string `json:"name"`
	}

	type nested struct {
		Inner tagged `json:"inner"`
	}

	type throughPointer struct {
		Inner *tagged
	}

	type throughSlice struct {
		Items []tagged
	}

	type throughMap struct {
		ByName map[string]*tagged
	}

	type throughArray struct {
		Pair [2]tagged
	}

	type embedded struct {
		tagged
	}

	type unexported struct {
		inner tagged //nolint:unused // Only its type is walked.
	}

	type recursive struct {
		Name     string
		Children []*recursive
	}

	type mapOfItself struct {
		Tree tree
	}

	type sliceOfItself struct {
		Nest nest
	}

	type arrayOfItself struct {
		Grid grid
	}

	type sliceAndMap struct {
		Rows rows
	}

	type ruled struct {
		From int
	}

	v := newStructValidator(t, httpvalidation.StructRule(ruled{}, noopStructRule))

	for name, tt := range map[string]struct {
		v    any
		want bool
	}{
		"tagged":                   {v: tagged{}, want: true},
		"pointer to tagged":        {v: &tagged{}, want: true},
		"nil pointer to tagged":    {v: (*tagged)(nil), want: true},
		"nested tagged":            {v: nested{}, want: true},
		"through a pointer":        {v: throughPointer{}, want: true},
		"through a slice":          {v: throughSlice{}, want: true},
		"through a map":            {v: throughMap{}, want: true},
		"through an array":         {v: throughArray{}, want: true},
		"embedded":                 {v: embedded{}, want: true},
		"struct rule":              {v: &ruled{}, want: true},
		"untagged":                 {v: untagged{}},
		"unexported field":         {v: unexported{}},
		"recursive":                {v: recursive{}},
		"map of itself":            {v: mapOfItself{}},
		"slice of itself":          {v: sliceOfItself{}},
		"array of itself":          {v: arrayOfItself{}},
		"slice and map":            {v: sliceAndMap{}},
		"map of itself, then tag":  {v: folder{}, want: true},
		"proto message":            {v: durationpb.New(0)},
		"map":                      {v: map[string]tagged{}},
		"slice of tagged structs":  {v: []tagged{}},
		"nil":                      {v: nil},
		"string":                   {v: "a"},
		"pointer to untagged":      {v: &untagged{}},
		"pointer to pointer to it": {v: new(*tagged), want: true},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, v.Supports(tt.v))
			assert.Equal(t, tt.want, v.Supports(tt.v), "the cached answer matches")
		})
	}
}

func TestStructSupportsProtoMessageWithRule(t *testing.T) {
	v := newStructValidator(t, httpvalidation.StructRule(&durationpb.Duration{}, noopStructRule))

	assert.True(t, v.Supports(durationpb.New(0)))
}

func TestStructNestedTagsThroughSet(t *testing.T) {
	type inner struct {
		Name string `json:"name" validate:"required"`
	}

	type outer struct {
		Inner inner `json:"inner"`
	}

	assert.Equal(t,
		[]httpvalidation.FieldError{{Path: path("inner", "name"), In: "body", Rule: "required"}},
		failure(t, httpvalidation.NewSet(newStructValidator(t)).Validate(t.Context(), outer{})),
	)
}

func TestStructTagBesideMapOfItself(t *testing.T) {
	v := folder{Tree: tree{"a": {"b": {}}}}

	assert.Equal(t,
		[]httpvalidation.FieldError{{Path: path("name"), In: "body", Rule: "required"}},
		failure(t, httpvalidation.NewSet(newStructValidator(t)).Validate(t.Context(), v)),
	)
}

// held is reachable only through an interface field.
type held struct {
	Name string `json:"name" validate:"required"`
}

// holder reaches held only through its interface field.
type holder struct {
	Payload any `json:"payload"`
}

func TestStructInterfaceField(t *testing.T) {
	for name, v := range map[string]holder{
		"value":   {Payload: held{}},
		"pointer": {Payload: &held{}},
	} {
		t.Run(name, func(t *testing.T) {
			sv := newStructValidator(t)

			assert.True(t, sv.Supports(v))
			assert.Equal(t,
				[]httpvalidation.FieldError{{Path: path("payload", "name"), In: "body", Rule: "required"}},
				failure(t, httpvalidation.NewSet(sv).Validate(t.Context(), v)),
			)
		})
	}
}

func TestStructProtoOneofSkipped(t *testing.T) {
	assert.False(t, newStructValidator(t).Supports(structpb.NewStringValue("a")))
}

func TestBindingAgreesWithEntries(t *testing.T) {
	type request struct {
		Page   int    `query:"page,omitempty" validate:"required"`
		ID     string `                       validate:"required" json:"id" param:"siteId"`
		Filter string `query:"filter[status]" validate:"required"`
	}

	entries := fields(t, request{})
	require.Len(t, entries, 3)

	for i, goName := range []string{"Page", "ID", "Filter"} {
		t.Run(goName, func(t *testing.T) {
			f, ok := reflect.TypeFor[request]().FieldByName(goName)
			require.True(t, ok)

			name, in, bound := httpvalidation.Binding(f)

			require.True(t, bound)
			assert.Equal(t, httpvalidation.Path{httpvalidation.NameSegment(name)}, entries[i].Path)
			assert.Equal(t, entries[i].In, in)
		})
	}
}

func TestBinding(t *testing.T) {
	type request struct {
		Page     int    `query:"page,omitempty"`
		ID       string `                       json:"id" param:"siteId"`
		Skipped  string `                       json:"-"`
		Untagged string
	}

	for goName, want := range map[string]struct {
		name, in string
		ok       bool
	}{
		"Page":     {name: "page", in: httpvalidation.InQuery, ok: true},
		"ID":       {name: "id", in: httpvalidation.InBody, ok: true},
		"Skipped":  {},
		"Untagged": {},
	} {
		t.Run(goName, func(t *testing.T) {
			f, ok := reflect.TypeFor[request]().FieldByName(goName)
			require.True(t, ok)

			name, in, bound := httpvalidation.Binding(f)

			assert.Equal(t, want.ok, bound)
			assert.Equal(t, want.name, name)
			assert.Equal(t, want.in, in)
		})
	}
}
