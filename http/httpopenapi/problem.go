package httpopenapi

import (
	"net/http"
	"reflect"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3gen"

	"go.saifmahmud.name/pkg/http/httpproblem"
	"go.saifmahmud.name/pkg/http/httpvalidation"
)

const (
	// problemComponent names the component of a problem as httpproblem writes it.
	problemComponent = "Problem"

	// validationComponent names the component of httpvalidation's 422 problem.
	validationComponent = "ValidationProblem"

	// codeMember is the problem member clients switch on.
	codeMember = "code"
)

// problemSchema returns the schema of a problem as httpproblem.Details encodes it. It's written by hand, since Details
// encodes through its own MarshalJSON, under names reflection can't see: the defined members, title and status
// required, and further members beside them.
func problemSchema() *openapi3.Schema {
	return &openapi3.Schema{
		Type: &openapi3.Types{openapi3.TypeObject},
		Properties: openapi3.Schemas{
			"type":     openapi3.NewSchemaRef("", openapi3.NewStringSchema()),
			codeMember: openapi3.NewSchemaRef("", openapi3.NewStringSchema()),
			"title":    openapi3.NewSchemaRef("", openapi3.NewStringSchema()),
			"status":   openapi3.NewSchemaRef("", openapi3.NewIntegerSchema()),
			"detail":   openapi3.NewSchemaRef("", openapi3.NewStringSchema()),
			"instance": openapi3.NewSchemaRef("", openapi3.NewStringSchema()),
		},
		Required:             []string{"title", "status"},
		AdditionalProperties: openapi3.AdditionalProperties{Has: new(true)},
	}
}

// validationSchema returns the schema of httpvalidation's 422 problem: a problem with code validation_failed and an
// errors member listing [httpvalidation.FieldError] entries, reflected through their json tags, in and rule required.
// path is set by hand, since reflection would describe each [httpvalidation.Segment] as an object: an array whose
// items are strings or non-negative integers.
func validationSchema() *openapi3.Schema {
	entry, err := openapi3gen.NewGenerator().GenerateSchemaRef(reflect.TypeFor[httpvalidation.FieldError]())
	if err != nil {
		panic("httpopenapi: validationSchema: " + err.Error())
	}

	entry.Value.Required = []string{"in", "rule"}

	for _, prop := range entry.Value.Properties {
		prop.Ref = ""
	}

	segment := &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeString, openapi3.TypeInteger}}

	entry.Value.Properties["path"] = openapi3.NewSchemaRef("", openapi3.NewArraySchema().WithItems(segment.WithMin(0)))

	return &openapi3.Schema{
		AllOf: openapi3.SchemaRefs{
			openapi3.NewSchemaRef(componentPrefix+problemComponent, nil),
			openapi3.NewSchemaRef("", &openapi3.Schema{
				Type: &openapi3.Types{openapi3.TypeObject},
				Properties: openapi3.Schemas{
					"code": openapi3.NewSchemaRef(
						"",
						&openapi3.Schema{
							Type:  &openapi3.Types{openapi3.TypeString},
							Const: (&httpvalidation.Error{}).Code(),
						},
					),
					"errors": openapi3.NewSchemaRef("", openapi3.NewArraySchema().WithItems(entry.Value)),
				},
				Required: []string{codeMember, "errors"},
			}),
		},
	}
}

// problemResponse returns the default response every operation documents: a problem.
func problemResponse() *openapi3.ResponseRef {
	desc := "Problem details."

	return &openapi3.ResponseRef{Value: &openapi3.Response{
		Description: &desc,
		Content: content(
			[]string{httpproblem.ContentType},
			openapi3.NewSchemaRef(componentPrefix+problemComponent, nil),
		),
	}}
}

// validationResponse returns the 422 response an operation accepting a type documents: httpvalidation's problem.
func validationResponse() *openapi3.ResponseRef {
	desc := http.StatusText(http.StatusUnprocessableEntity)

	return &openapi3.ResponseRef{Value: &openapi3.Response{
		Description: &desc,
		Content: content(
			[]string{httpproblem.ContentType},
			openapi3.NewSchemaRef(componentPrefix+validationComponent, nil),
		),
	}}
}
