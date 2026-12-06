package httpvalidation

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"

	"github.com/go-playground/validator/v10"
)

// Where a field's value comes from, as Binding and FieldError.In report it.
const (
	// InBody is the request body: a field with a json tag, or, in a validation entry, one with no binding tag.
	InBody = "body"
	// InPath is a path parameter: a field with a param tag.
	InPath = "path"
	// InQuery is the query string: a field with a query tag.
	InQuery = "query"
	// InForm is a form body: a field with a form tag.
	InForm = "form"
	// InHeader is a request header: a field with a header tag.
	InHeader = "header"
)

// bindingTags are the struct tags a field binds from, in the order a field's name is taken from them, with where
// each one's value comes from.
var bindingTags = []struct {
	tag string
	in  string
}{
	{tag: "json", in: InBody},
	{tag: "param", in: InPath},
	{tag: "query", in: InQuery},
	{tag: "form", in: InForm},
	{tag: "header", in: InHeader},
}

// StructValidator checks a struct's validate tags and the struct rules registered for its types, on
// go-playground/validator with required structs enabled, so required on a struct field fails at its zero value. It
// passes a value that isn't a struct or a pointer to one, and a struct without validate tags. A tag it doesn't know
// panics when a struct carrying it is validated. It's safe for concurrent use.
type StructValidator struct {
	validate  *validator.Validate
	ruleTypes map[reflect.Type]struct{}
	supported sync.Map
}

// NewStructValidator returns a StructValidator running the given rules, leaving out a nil rule. It fails with
// ErrInvalidRule for a rule go-playground would refuse, and with ErrDuplicateRule for two field rules for one tag or
// two struct rules for one type, each carrying the tag or type.
func NewStructValidator(rules ...Rule) (*StructValidator, error) {
	v := validator.New(validator.WithRequiredStructEnabled())

	v.RegisterTagNameFunc(fieldName)

	seen := &seenRules{tags: map[string]struct{}{}, types: map[reflect.Type]struct{}{}}

	for _, r := range rules {
		if isNil(r) {
			continue
		}

		if err := r.register(v, seen); err != nil {
			return nil, err
		}
	}

	return &StructValidator{validate: v, ruleTypes: seen.types}, nil
}

// Supports reports whether v is a struct, or a pointer to one, that carries a validate tag or has a struct rule, or
// reaches a type that does through its exported fields, pointers, slices, arrays or maps, or has a field of interface
// type, whose value go-playground walks too. A field tagged protobuf_oneof, a proto oneof, doesn't count, so a proto
// message isn't supported unless a struct rule names its type. The answer is computed once per type.
func (s *StructValidator) Supports(v any) bool {
	t := reflect.TypeOf(v)

	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	if t == nil || t.Kind() != reflect.Struct {
		return false
	}

	if answer, cached := s.supported.Load(t); cached {
		supported, _ := answer.(bool)

		return supported
	}

	ok := s.reaches(t, map[reflect.Type]struct{}{})

	s.supported.Store(t, ok)

	return ok
}

// reaches reports whether t, or a type it reaches through exported or embedded fields, pointers, slices, arrays or
// maps, carries a validate tag or has a struct rule, or is an interface, whose dynamic value can't be known from the
// type. visited holds the struct types already walked, so a recursive type ends.
func (s *StructValidator) reaches(t reflect.Type, visited map[reflect.Type]struct{}) bool {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
		t = t.Elem()
	}

	if t.Kind() == reflect.Interface {
		return true
	}

	if t.Kind() != reflect.Struct {
		return false
	}

	if _, ok := visited[t]; ok {
		return false
	}

	visited[t] = struct{}{}

	if _, ok := s.ruleTypes[t]; ok {
		return true
	}

	for f := range t.Fields() {
		// go-playground skips unexported fields that aren't embedded.
		if !f.IsExported() && !f.Anonymous {
			continue
		}

		// protoc-gen-go marks a oneof's interface field this way; its cases are proto messages or scalars.
		if _, ok := f.Tag.Lookup("protobuf_oneof"); ok {
			continue
		}

		if _, ok := f.Tag.Lookup("validate"); ok || s.reaches(f.Type, visited) {
			return true
		}
	}

	return false
}

// Validate checks v, handing ctx to the rules it runs, and returns an *Error listing every failure, or nil. Each
// entry names its field by its full path from v, each segment by the field's first json, param, query, form or
// header name, or its Go name with none, leaving out an embedded struct without one. Its in comes from the binding
// tag of the outermost field on the path that isn't such an embedded struct.
func (s *StructValidator) Validate(ctx context.Context, v any) error {
	err := s.validate.StructCtx(ctx, v)

	if errs, ok := errors.AsType[validator.ValidationErrors](err); ok {
		root := reflect.TypeOf(v)
		fields := make([]FieldError, 0, len(errs))

		for _, fe := range errs {
			fields = append(fields, fieldError(root, fe))
		}

		return &Error{Fields: fields}
	}

	if _, ok := errors.AsType[*validator.InvalidValidationError](err); ok {
		return nil
	}

	return err
}

// fieldName names a struct field by its first binding tag, or its Go name with none.
func fieldName(f reflect.StructField) string {
	if name, _, ok := Binding(f); ok {
		return name
	}

	return f.Name
}

// Binding returns the name f binds from and where its value comes from (InBody, InPath, InQuery, InForm or
// InHeader), taken from the first of its json, param, query, form and header tags that names it. For a top-level
// field that isn't an untagged embedded struct, that's the name and location a validation entry for f carries; a
// nested field's entry carries its full path and the outermost field's location instead. It reports false when no binding tag names f, a tag whose name is empty
// or - not counting, leaving the caller to apply its own fallback; a validation entry falls back to the Go name, in
// the body.
func Binding(f reflect.StructField) (string, string, bool) {
	for _, b := range bindingTags {
		tagged, _, _ := strings.Cut(f.Tag.Get(b.tag), ",")

		if tagged != "" && tagged != "-" {
			return tagged, b.in, true
		}
	}

	return "", "", false
}

// fieldError builds the entry for fe, raised validating a value of type root.
func fieldError(root reflect.Type, fe validator.FieldError) FieldError {
	entry := FieldError{In: InBody, Rule: fe.Tag(), Param: fe.Param()}

	if fe.Field() == "" {
		return entry
	}

	entry.Field, entry.In = path(root, splitPath(fe.Namespace()), splitPath(fe.StructNamespace()))

	return entry
}

// segment is one step of a go-playground namespace: a field name followed by its subscripts, such as items[1].
type segment struct {
	name       string
	subscripts string
}

// splitPath splits a go-playground namespace at the dots outside its subscripts.
func splitPath(ns string) []segment {
	var (
		segments []segment
		start    int
		depth    int
	)

	for i, r := range ns {
		switch {
		case r == '[':
			depth++
		case r == ']' && depth > 0:
			depth--
		case r == '.' && depth == 0:
			segments = append(segments, newSegment(ns[start:i]))
			start = i + 1
		}
	}

	return append(segments, newSegment(ns[start:]))
}

// newSegment splits s into its name and its subscripts.
func newSegment(s string) segment {
	if i := strings.IndexByte(s, '['); i >= 0 {
		return segment{name: s[:i], subscripts: s[i:]}
	}

	return segment{name: s}
}

// path names a field from its namespace and struct namespace, both starting with the validated type's name, and
// reports where its value came from. It walks the struct namespace's Go names over root, leaving out embedded
// structs without a binding tag; past a name root doesn't have, as a struct rule may report, the rest is kept as
// given.
func path(root reflect.Type, names, goNames []segment) (string, string) {
	var (
		parts []string
		in    string
	)

	t := root

	for i := 1; i < len(names); i++ {
		f, ok := structField(t, goNames, i)

		if !ok {
			for _, s := range names[i:] {
				parts = append(parts, s.name+s.subscripts)
			}

			break
		}

		_, bound, tagged := Binding(f)

		if f.Anonymous && !tagged {
			t = f.Type

			continue
		}

		if in == "" {
			in = InBody

			if tagged {
				in = bound
			}
		}

		parts = append(parts, names[i].name+names[i].subscripts)
		t = elem(f.Type, strings.Count(names[i].subscripts, "["))
	}

	if in == "" {
		in = InBody
	}

	return strings.Join(parts, "."), in
}

// structField returns the field of struct type t, or of the struct it points to, named by goNames[i].
func structField(t reflect.Type, goNames []segment, i int) (reflect.StructField, bool) {
	if t == nil || i >= len(goNames) {
		return reflect.StructField{}, false
	}

	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	if t.Kind() != reflect.Struct {
		return reflect.StructField{}, false
	}

	return t.FieldByName(goNames[i].name)
}

// elem returns the type reached from t through n subscripts, each into a slice, array or map's elements.
func elem(t reflect.Type, n int) reflect.Type {
	for range n {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}

		switch t.Kind() { //nolint:exhaustive // Only these kinds take a subscript.
		case reflect.Slice, reflect.Array, reflect.Map:
			t = t.Elem()
		default:
			return nil
		}
	}

	return t
}
