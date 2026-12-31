package httpvalidation

import (
	"cmp"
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
// type. visited holds every type already walked, so one that contains itself ends.
func (s *StructValidator) reaches(t reflect.Type, visited map[reflect.Type]struct{}) bool {
	if _, ok := visited[t]; ok {
		return false
	}

	visited[t] = struct{}{}

	switch t.Kind() { //nolint:exhaustive // Any other kind reaches no further type.
	case reflect.Interface:
		return true
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		return s.reaches(t.Elem(), visited)
	case reflect.Struct:
	default:
		return false
	}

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

// Validate checks v, handing ctx to the rules it runs, and returns an [*Error] listing every failure, or nil. Each
// entry names its field by its full path from v: a name segment for each field, by its first json, param, query, form
// or header name, or its Go name with none, leaving out an embedded struct without one; an index segment for each
// slice or array subscript; and a name segment holding each map key's text, whatever the key's type. Its in comes from
// the binding tag of the outermost field on the path that isn't such an embedded struct.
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

// Binding returns the name f binds from and where its value comes from ([InBody], [InPath], [InQuery], [InForm]
// or [InHeader]), taken from the first of its json, param, query, form and header tags that names it. For a top-level
// field that isn't an untagged embedded struct, that's the name a validation entry for f carries as its whole path,
// and its location; a nested field's entry carries its full path and the outermost field's location instead. It
// reports false when no binding tag names f, a tag whose name is empty or - not counting, leaving the caller to apply
// its own fallback; a validation entry falls back to the Go name, in the body.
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

	// go-playground names every alternative of a failed or-group with its parameter, then gives the last one's again.
	if strings.Contains(entry.Rule, "|") {
		entry.Param = ""
	}

	if fe.Field() == "" {
		return entry
	}

	entry.Path, entry.In = fieldPath(root, fe.Namespace(), fe.StructNamespace())

	return entry
}

// fieldPath builds a field's path from go-playground's namespace for it, with binding names, and its struct
// namespace, with Go names, and reports where its value came from. It walks the struct namespace's Go names over
// root's fields, leaving out embedded structs without a binding tag, and splits each field's subscripts by the levels
// its type has, since go-playground writes map keys unescaped. Past the fields the walk knows, as a struct rule may
// report, the rest parses with [ParsePath]. Text neither can split becomes one name segment, so a path never fails
// validation.
func fieldPath(root reflect.Type, ns, structNs string) (Path, string) {
	root = deref(root)

	// go-playground starts both namespaces with the validated type's name, unless it has none.
	if name := root.Name(); name != "" {
		ns = strings.TrimPrefix(ns, name+".")
		structNs = strings.TrimPrefix(structNs, name+".")
	}

	var (
		path Path
		in   string
	)

	t := root

	for {
		goName := fieldToken(structNs)

		f, ok := structField(t, goName)

		if !ok {
			break
		}

		name := boundName(ns, f)
		ns, structNs = ns[len(name):], structNs[len(goName):]

		if _, bound, tagged := Binding(f); !f.Anonymous || tagged {
			if in == "" {
				in = cmp.Or(bound, InBody)
			}

			subs, n, next, split := subscripts(f.Type, ns)
			path = append(append(path, NameSegment(name)), subs...)

			if !split {
				return append(path, NameSegment(ns[n:])), in
			}

			ns, structNs, t = ns[n:], strings.TrimPrefix(structNs, ns[:n]), next
		} else {
			t = f.Type
		}

		rest, dotted := strings.CutPrefix(ns, ".")

		if !dotted {
			break
		}

		ns, structNs = rest, strings.TrimPrefix(structNs, ".")
	}

	if ns != "" {
		rest, err := ParsePath(ns)
		if err != nil {
			rest = Path{NameSegment(ns)}
		}

		path = append(path, rest...)
	}

	return path, cmp.Or(in, InBody)
}

// boundName returns the name at the start of namespace ns for field f: f's binding name whole, when ns starts with it
// followed by a subscript, a dot or nothing, since a binding name may hold a dot or a bracket (filter[status]); and
// otherwise, as when a struct rule reports a name of its own, the text up to the first subscript or dot.
func boundName(ns string, f reflect.StructField) string {
	name := fieldName(f)

	if rest, ok := strings.CutPrefix(ns, name); ok && (rest == "" || rest[0] == '.' || rest[0] == '[') {
		return name
	}

	return fieldToken(ns)
}

// fieldToken returns the field name at the start of a namespace, up to its first subscript or dot.
func fieldToken(ns string) string {
	if i := strings.IndexAny(ns, ".["); i >= 0 {
		return ns[:i]
	}

	return ns
}

// structField returns the field named goName of struct type t, or of the struct it points to.
func structField(t reflect.Type, goName string) (reflect.StructField, bool) {
	t = deref(t)

	if t.Kind() != reflect.Struct {
		return reflect.StructField{}, false
	}

	return t.FieldByName(goName)
}

// subscripts reads the subscripts at the start of s into segments, one per level of t they index: an index into a
// slice or array, and a name holding the key's text into a map, whatever the key's type. It returns the segments, the
// bytes read and the type they reach, and stops at text that opens no subscript, or one t has no level for. It reports
// false when a subscript can't be split, the bytes read ending before it.
func subscripts(t reflect.Type, s string) (Path, int, reflect.Type, bool) {
	var (
		segments Path
		n        int
	)

	for strings.HasPrefix(s[n:], "[") {
		t = deref(t)

		var end int

		switch t.Kind() { //nolint:exhaustive // Only these kinds take a subscript.
		case reflect.Slice, reflect.Array:
			end = strings.IndexByte(s[n:], ']')

			if end < 0 {
				return segments, n, t, false
			}

			i, ok := index(s[n+1 : n+end])

			if !ok {
				return segments, n, t, false
			}

			segments = append(segments, IndexSegment(i))
		case reflect.Map:
			end = keyEnd(s[n:], nests(t.Elem()))

			if end < 0 {
				return segments, n, t, false
			}

			segments = append(segments, NameSegment(s[n+1:n+end]))
		default:
			return segments, n, t, true
		}

		n += end + 1
		t = t.Elem()
	}

	return segments, n, t, true
}

// keyEnd returns the index of the bracket closing the map key s opens with: the first ] ending s or followed by a
// dot, or by another subscript when nested. go-playground writes keys unescaped, so a ] inside a key is told apart
// only by what follows it. It returns -1 when no ] qualifies.
func keyEnd(s string, nested bool) int {
	for i := 1; i < len(s); i++ {
		if s[i] == ']' && (i+1 == len(s) || s[i+1] == '.' || (nested && s[i+1] == '[')) {
			return i
		}
	}

	return -1
}

// nests reports whether a value of type t may take a subscript of its own: a slice, array or map, or an interface,
// whose dynamic value may be one.
func nests(t reflect.Type) bool {
	switch deref(t).Kind() { //nolint:exhaustive // Only these kinds take a subscript.
	case reflect.Slice, reflect.Array, reflect.Map, reflect.Interface:
		return true
	default:
		return false
	}
}

// deref returns the type t points to, through any number of pointers.
func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	return t
}
