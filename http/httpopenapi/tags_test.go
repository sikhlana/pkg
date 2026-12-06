package httpopenapi_test

import (
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpopenapi"
)

// property returns the schema of field f of the unnamed struct T, described inline as a response, and whether T's
// schema lists f as required.
func property[T any](t *testing.T) (any, bool) {
	t.Helper()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/f", ok, httpopenapi.Responds[T](http.StatusOK))
	}))

	load(t, e, httpopenapi.DefaultPath)

	schema, isObject := at(t, raw(t, e), "paths", "/f", "get", "responses", "200", "content", "application/json", "schema").(map[string]any)
	assert.True(t, isObject)

	list, _ := schema["required"].([]any)

	return at(t, schema, "properties", "f"), slices.Contains(list, any("f"))
}

// str and num are the schemas openapi3gen gives a string and an int.
var (
	str = map[string]any{"type": "string"}
	num = map[string]any{"type": "integer"}
)

// with returns base with the keywords of extra added.
func with(base map[string]any, extra map[string]any) map[string]any {
	out := map[string]any{}

	maps.Copy(out, base)

	maps.Copy(out, extra)

	return out
}

// arr returns the schema of a []string field without omitempty, which allows null, with extra keywords on the array
// and on its items.
func arr(extra, items map[string]any) map[string]any {
	return with(map[string]any{"type": []any{"array", "null"}, "items": with(str, items)}, extra)
}

// obj returns the schema of a map[string]int field without omitempty, which allows null, with extra keywords on the
// object.
func obj(extra map[string]any) map[string]any {
	return with(map[string]any{"type": []any{"object", "null"}, "additionalProperties": num}, extra)
}

func TestValidateTagsBecomeKeywords(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		got      func(t *testing.T) (any, bool)
		want     any
		required bool
	}{
		"required": {
			got: property[struct {
				F string `json:"f" validate:"required"`
			}],
			want: str, required: true,
		},
		"required after omitempty": {
			got: property[struct {
				F string `json:"f" validate:"omitempty,required"`
			}],
			want: str,
		},
		"required after omitnil on a string": {
			got: property[struct {
				F string `json:"f" validate:"omitnil,required"`
			}],
			want: str, required: true,
		},
		"required after omitnil on a pointer": {
			got: property[struct {
				F *string `json:"f" validate:"omitnil,required"`
			}],
			want: map[string]any{"type": []any{"string", "null"}},
		},
		"required after omitzero": {
			got: property[struct {
				F string `json:"f" validate:"omitzero,required"`
			}],
			want: str,
		},
		"string min": {
			got: property[struct {
				F string `json:"f" validate:"min=2"`
			}],
			want: with(str, map[string]any{"minLength": 2.0}),
		},
		"string max": {
			got: property[struct {
				F string `json:"f" validate:"max=5"`
			}],
			want: with(str, map[string]any{"maxLength": 5.0}),
		},
		"string len": {
			got: property[struct {
				F string `json:"f" validate:"len=3"`
			}],
			want: with(str, map[string]any{"minLength": 3.0, "maxLength": 3.0}),
		},
		"string gte lte": {
			got: property[struct {
				F string `json:"f" validate:"gte=2,lte=5"`
			}],
			want: with(str, map[string]any{"minLength": 2.0, "maxLength": 5.0}),
		},
		"string gt lt": {
			got: property[struct {
				F string `json:"f" validate:"gt=2,lt=5"`
			}],
			want: with(str, map[string]any{"minLength": 3.0, "maxLength": 4.0}),
		},
		"slice min max": {
			got: property[struct {
				F []string `json:"f" validate:"min=1,max=3"`
			}],
			want: arr(map[string]any{"minItems": 1.0, "maxItems": 3.0}, nil),
		},
		"slice len": {
			got: property[struct {
				F []string `json:"f" validate:"len=2"`
			}],
			want: arr(map[string]any{"minItems": 2.0, "maxItems": 2.0}, nil),
		},
		"slice gte lte": {
			got: property[struct {
				F []string `json:"f" validate:"gte=1,lte=3"`
			}],
			want: arr(map[string]any{"minItems": 1.0, "maxItems": 3.0}, nil),
		},
		"slice gt lt": {
			got: property[struct {
				F []string `json:"f" validate:"gt=1,lt=5"`
			}],
			want: arr(map[string]any{"minItems": 2.0, "maxItems": 4.0}, nil),
		},
		"map min max": {
			got: property[struct {
				F map[string]int `json:"f" validate:"min=1,max=3"`
			}],
			want: obj(map[string]any{"minProperties": 1.0, "maxProperties": 3.0}),
		},
		"map len": {
			got: property[struct {
				F map[string]int `json:"f" validate:"len=2"`
			}],
			want: obj(map[string]any{"minProperties": 2.0, "maxProperties": 2.0}),
		},
		"number min max": {
			got: property[struct {
				F int `json:"f" validate:"min=1,max=10"`
			}],
			want: with(num, map[string]any{"minimum": 1.0, "maximum": 10.0}),
		},
		"number len": {
			got: property[struct {
				F int `json:"f" validate:"len=4"`
			}],
			want: with(num, map[string]any{"minimum": 4.0, "maximum": 4.0}),
		},
		"number gte lte": {
			got: property[struct {
				F int `json:"f" validate:"gte=1,lte=10"`
			}],
			want: with(num, map[string]any{"minimum": 1.0, "maximum": 10.0}),
		},
		"number gt lt": {
			got: property[struct {
				F int `json:"f" validate:"gt=0,lt=10"`
			}],
			want: with(num, map[string]any{"exclusiveMinimum": 0.0, "exclusiveMaximum": 10.0}),
		},
		"float gt": {
			got: property[struct {
				F float64 `json:"f" validate:"gt=0"`
			}],
			want: map[string]any{"type": "number", "format": "double", "exclusiveMinimum": 0.0},
		},
		"string oneof quoted": {
			got: property[struct {
				F string `json:"f" validate:"oneof='a b' c"`
			}],
			want: with(str, map[string]any{"enum": []any{"a b", "c"}}),
		},
		"number oneof": {
			got: property[struct {
				F int `json:"f" validate:"oneof=1 2"`
			}],
			want: with(num, map[string]any{"enum": []any{1.0, 2.0}}),
		},
		"slice oneof not mapped": {
			got: property[struct {
				F []string `json:"f" validate:"oneof=a b"`
			}],
			want: arr(nil, nil),
		},
		"email": {
			got: property[struct {
				F string `json:"f" validate:"email"`
			}],
			want: with(str, map[string]any{"format": "email"}),
		},
		"uri": {
			got: property[struct {
				F string `json:"f" validate:"uri"`
			}],
			want: with(str, map[string]any{"format": "uri"}),
		},
		"uuid": {
			got: property[struct {
				F string `json:"f" validate:"uuid"`
			}],
			want: with(str, map[string]any{"format": "uuid"}),
		},
		"hostname": {
			got: property[struct {
				F string `json:"f" validate:"hostname"`
			}],
			want: with(str, map[string]any{"format": "hostname"}),
		},
		"ipv4": {
			got: property[struct {
				F string `json:"f" validate:"ipv4"`
			}],
			want: with(str, map[string]any{"format": "ipv4"}),
		},
		"ipv6": {
			got: property[struct {
				F string `json:"f" validate:"ipv6"`
			}],
			want: with(str, map[string]any{"format": "ipv6"}),
		},
		"url": {
			got: property[struct {
				F string `json:"f" validate:"url"`
			}],
			want: with(str, map[string]any{"format": "uri"}),
		},
		"format on a number not mapped": {
			got: property[struct {
				F int `json:"f" validate:"email"`
			}],
			want: num,
		},
		"datetime rfc 3339": {
			got: property[struct {
				F string `json:"f" validate:"datetime=2006-01-02T15:04:05Z07:00"`
			}],
			want: with(str, map[string]any{"format": "date-time"}),
		},
		"datetime date": {
			got: property[struct {
				F string `json:"f" validate:"datetime=2006-01-02"`
			}],
			want: with(str, map[string]any{"format": "date"}),
		},
		"element rules": {
			got: property[struct {
				F []string `json:"f" validate:"max=10,dive,email"`
			}],
			want: arr(map[string]any{"maxItems": 10.0}, map[string]any{"format": "email"}),
		},
		"container rule stays on the container": {
			got: property[struct {
				F []string `json:"f" validate:"max=10"`
			}],
			want: arr(map[string]any{"maxItems": 10.0}, nil),
		},
		"described tags": {
			got: property[struct {
				F string `json:"f" validate:"required,max=64" description:"The site's display name."`
			}],
			want:     with(str, map[string]any{"maxLength": 64.0, "description": "The site's display name."}),
			required: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, required := tc.got(t)

			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.required, required)
		})
	}
}

func TestValidateTagGrammar(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		got      func(t *testing.T) (any, bool)
		want     any
		required bool
	}{
		"0x2C is a literal comma": {
			got: property[struct {
				F string `json:"f" validate:"oneof=a0x2Cb c"`
			}],
			want: with(str, map[string]any{"enum": []any{"a,b", "c"}}),
		},
		"alternatives left out whole": {
			got: property[struct {
				F string `json:"f" validate:"required|min=1,max=3"`
			}],
			want: with(str, map[string]any{"maxLength": 3.0}),
		},
		"dive with keys": {
			got: property[struct {
				F map[string]int `json:"f" validate:"max=5,dive,keys,max=3,endkeys,gte=1"`
			}],
			want: map[string]any{
				"type":                 []any{"object", "null"},
				"maxProperties":        5.0,
				"propertyNames":        with(str, map[string]any{"maxLength": 3.0}),
				"additionalProperties": with(num, map[string]any{"minimum": 1.0}),
			},
		},
		"required after dive applies to elements only": {
			got: property[struct {
				F []string `json:"f" validate:"dive,required"`
			}],
			want: arr(nil, nil),
		},
		"datetime with another layout": {
			got: property[struct {
				F string `json:"f" validate:"datetime=Jan 2"`
			}],
			want: str,
		},
		"time bound without a parameter": {
			got: property[struct {
				F time.Time `json:"f" validate:"gt"`
			}],
			want: with(str, map[string]any{"format": "date-time"}),
		},
		"rules without a counterpart": {
			got: property[struct {
				F string `json:"f" validate:"required_if=Kind a,eqfield=Other,sitecode"`
			}],
			want: str,
		},
		"bytes length rules not mapped": {
			got: property[struct {
				F []byte `json:"f" validate:"min=1,max=16,len=4"`
			}],
			want: map[string]any{"type": []any{"string", "null"}, "format": "byte"},
		},
		"non-finite bound": {
			got: property[struct {
				F float64 `json:"f" validate:"gt=Inf,oneof=NaN 1"`
			}],
			want: map[string]any{"type": "number", "format": "double"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, required := tc.got(t)

			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.required, required)
		})
	}
}

// optional has fields whose zero value omitempty lets skip their rules.
type optional struct {
	Nick  string   `json:"nick"  validate:"omitempty,min=3"          description:"A nickname."`
	Email string   `json:"email" validate:"omitempty,email"`
	Color string   `json:"color" validate:"omitempty,oneof=red blue"`
	Age   int      `json:"age"   validate:"omitempty,gte=18"`
	Tags  []string `json:"tags"  validate:"omitempty,min=1"`
}

func TestValidateTagsAdmitTheZeroValueAfterOmitempty(t *testing.T) {
	t.Parallel()

	e := router(t, httpopenapi.Params{}, recording(func(g *httpopenapi.Group) {
		g.GET("/o", ok, httpopenapi.Responds[optional](http.StatusOK))
	}))

	props := at(t, raw(t, e), "components", "schemas", "httpopenapi_test.optional", "properties")

	assert.Equal(t, map[string]any{
		"description": "A nickname.",
		"anyOf":       []any{map[string]any{"const": ""}, with(str, map[string]any{"minLength": 3.0})},
	}, at(t, props, "nick"))
	assert.Equal(t, with(str, map[string]any{"enum": []any{"red", "blue", ""}}), at(t, props, "color"))

	schema := component(t, load(t, e, httpopenapi.DefaultPath), "httpopenapi_test.optional")
	visit := func(v any) error {
		return schema.VisitJSON(
			v,
			openapi3.EnableJSONSchema2020(),
			openapi3.EnableFormatValidation(),
			openapi3.WithStringFormatValidator(
				"email",
				openapi3.NewRegexpFormatValidator(openapi3.FormatOfStringForEmail),
			),
		)
	}

	require.NoError(t, visit(decoded(t, optional{})))
	require.NoError(
		t,
		visit(decoded(t, optional{Nick: "abc", Email: "a@example.com", Color: "red", Age: 18, Tags: []string{"x"}})),
	)

	for name, bad := range map[string]map[string]any{
		"short nick":    {"nick": "ab"},
		"invalid email": {"email": "not-an-email"},
		"unknown color": {"color": "green"},
		"under age":     {"age": 5.0},
		"empty tags":    {"tags": []any{}},
	} {
		assert.Error(t, visit(bad), name)
	}
}

func TestValidateTagsRulesBeforeOmitemptyKeepTheZeroValueOut(t *testing.T) {
	t.Parallel()

	got, _ := property[struct {
		F string `json:"f" validate:"min=3,omitempty"`
	}](t)

	assert.Equal(t, with(str, map[string]any{"minLength": 3.0}), got)
}

func TestValidateTagsOmitnilOnAStringKeepsTheZeroValueOut(t *testing.T) {
	t.Parallel()

	got, _ := property[struct {
		F string `json:"f" validate:"omitnil,min=3"`
	}](t)

	assert.Equal(t, with(str, map[string]any{"minLength": 3.0}), got)
}
