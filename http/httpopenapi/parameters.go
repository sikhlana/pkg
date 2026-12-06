package httpopenapi

import (
	"reflect"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"

	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// template returns an Echo route's path as an OpenAPI path template, read as Echo's router reads it: "" is "/", a
// missing leading "/" is added, each unescaped ":" followed by the next of params, the parameter names Echo parsed
// for the route, is written "{name}", wherever it sits in a segment, and an escaped "\:" is a literal ":".
func template(path string, params []string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	var b strings.Builder

	next := 0

	for i := 0; i < len(path); {
		switch {
		case strings.HasPrefix(path[i:], `\:`):
			b.WriteByte(':')

			i += 2
		case path[i] == ':' && next < len(params) && strings.HasPrefix(path[i+1:], params[next]):
			b.WriteString("{" + params[next] + "}")

			i += 1 + len(params[next])
			next++
		default:
			b.WriteByte(path[i])

			i++
		}
	}

	return b.String()
}

// pathParameters returns a required string path parameter for each of names.
func pathParameters(names []string) []*openapi3.Parameter {
	params := make([]*openapi3.Parameter, 0, len(names))

	for _, name := range names {
		params = append(params, &openapi3.Parameter{
			Name:     name,
			In:       openapi3.ParameterInPath,
			Required: true,
			Schema:   openapi3.NewSchemaRef("", openapi3.NewStringSchema()),
		})
	}

	return params
}

// parameterRefs wraps each of params in a reference holding it.
func parameterRefs(params []*openapi3.Parameter) openapi3.Parameters {
	if len(params) == 0 {
		return nil
	}

	refs := make(openapi3.Parameters, 0, len(params))

	for _, p := range params {
		refs = append(refs, &openapi3.ParameterRef{Value: p})
	}

	return refs
}

// boundField is a field of an accepted struct and where its value comes from: a path, query or header parameter,
// a form value, or the body.
type boundField struct {
	field reflect.StructField
	name  string
	in    string
	flat  flatField
}

// boundFields returns the fields of struct t as a request binds them, an embedded struct without a binding tag
// counting as t's own fields, as Echo's binder takes them. A field with a param, query or header tag, taken in that
// order, is that parameter even beside a json tag, since Echo's binder fills it from there too; any other field is
// placed by httpvalidation.Binding, and one without a binding tag is a body field under its Go name. Of fields bound
// under one name from one place, the shallowest wins, by dominant's rule. Unexported fields, json:"-" body fields,
// and funcs and channels are left out.
func boundFields(t reflect.Type) []boundField {
	all := walkBound(t, nil, map[reflect.Type]bool{})
	flat := make([]flatField, 0, len(all))

	for _, b := range all {
		flat = append(flat, b.flat)
	}

	var fields []boundField

	for _, f := range dominant(flat) {
		i := slices.IndexFunc(all, func(b boundField) bool { return slices.Equal(b.flat.index, f.index) })
		fields = append(fields, all[i])
	}

	return fields
}

// walkBound walks t for boundFields, its fields' indexes starting with prefix. embedding holds the structs embedded on
// the way here, so an embedding cycle ends.
func walkBound(t reflect.Type, prefix []int, embedding map[reflect.Type]bool) []boundField {
	if embedding[t] {
		return nil
	}

	embedding[t] = true
	defer delete(embedding, t)

	var fields []boundField

	for f := range t.Fields() {
		if !f.IsExported() && !f.Anonymous {
			continue
		}

		index := append(slices.Clone(prefix), f.Index...)
		param, paramIn := parameterTag(f)
		name, in, bound := httpvalidation.Binding(f)

		if f.Anonymous && param == "" && !bound {
			if e := deref(f.Type); e.Kind() == reflect.Struct {
				fields = append(fields, walkBound(e, index, embedding)...)
			}

			continue
		}

		switch {
		case param != "":
			fields = append(fields, newBoundField(f, index, param, paramIn, true))
		case bound && (in != httpvalidation.InBody || describable(f.Type)):
			fields = append(fields, newBoundField(f, index, name, in, true))
		case f.IsExported() && f.Tag.Get("json") != "-" && describable(f.Type):
			fields = append(fields, newBoundField(f, index, f.Name, httpvalidation.InBody, false))
		}
	}

	return fields
}

// newBoundField returns f, at index from the struct walked, bound under name from in, keyed by both for dominant.
func newBoundField(f reflect.StructField, index []int, name, in string, tagged bool) boundField {
	return boundField{
		field: f,
		name:  name,
		in:    in,
		flat:  flatField{field: f, index: index, tagged: tagged, key: in + " " + name},
	}
}

// parameterTag returns the name f's first param, query or header tag gives it and where that puts it, or empty
// when it has none.
func parameterTag(f reflect.StructField) (string, string) {
	for _, tag := range []struct{ tag, in string }{
		{tag: "param", in: httpvalidation.InPath},
		{tag: "query", in: httpvalidation.InQuery},
		{tag: "header", in: httpvalidation.InHeader},
	} {
		if name := tagName(f, tag.tag); name != "" {
			return name, tag.in
		}
	}

	return "", ""
}

// openAPIIn maps where httpvalidation says a field comes from to the parameter location it documents, reporting
// false for the body and a form.
func openAPIIn(in string) (string, bool) {
	switch in {
	case httpvalidation.InPath:
		return openapi3.ParameterInPath, true
	case httpvalidation.InQuery:
		return openapi3.ParameterInQuery, true
	case httpvalidation.InHeader:
		return openapi3.ParameterInHeader, true
	default:
		return "", false
	}
}

// tagName returns the name f's tag gives it, or empty when the tag is missing, empty or -.
func tagName(f reflect.StructField, tag string) string {
	name, _, _ := strings.Cut(f.Tag.Get(tag), ",")

	if name == "-" {
		return ""
	}

	return name
}

// deref returns t with its pointers removed.
func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	return t
}

// describable reports whether a field of type t has a schema: openapi3gen leaves funcs and channels out.
func describable(t reflect.Type) bool {
	k := deref(t).Kind()

	return k != reflect.Func && k != reflect.Chan
}
