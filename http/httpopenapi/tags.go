package httpopenapi

import (
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// ruleSet is a validate tag parsed for the schema keywords it can map to: the rules on a value; whether it's
// required, not after omitempty or omitzero, and whether it's required after omitnil, which counts only on a value
// that can't be nil; whether omitempty or omitzero comes before every rule, so its zero value skips them all; and the
// rules dive and keys put on its elements and map keys.
type ruleSet struct {
	required              bool
	requiredUnlessNilable bool
	omitted               bool
	rules                 []rule
	elem                  *ruleSet
	keys                  *ruleSet
}

// requiredFor reports whether a field of type t is required: required counts after omitnil unless t can be nil, since
// omitnil skips only a nil value.
func (rs ruleSet) requiredFor(t reflect.Type) bool {
	if rs.required {
		return true
	}

	switch t.Kind() { //nolint:exhaustive // Only these kinds can be nil.
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface, reflect.Chan, reflect.Func:
		return false
	default:
		return rs.requiredUnlessNilable
	}
}

// rule is one validate rule and its parameter.
type rule struct {
	name  string
	param string
}

// formats are the validate rules that name a string format, with the format each maps to.
func formats(name string) (string, bool) {
	switch name {
	case "email", "uri", "uuid", "hostname", "ipv4", "ipv6":
		return name, true
	case "url":
		return "uri", true
	default:
		return "", false
	}
}

// parseValidate parses a go-playground validate tag by its documented grammar: "," separates rules, with 0x2C a
// literal comma and 0x7C a literal "|"; a rule holding "|" is a set of alternatives, which is left out whole; dive
// moves to the elements, and keys and endkeys bracket map-key rules after it; "=" separates a rule from its
// parameter; and required counts unless omitempty, omitnil or omitzero comes before it.
func parseValidate(tag string) ruleSet {
	var root ruleSet

	cur, container := &root, &root
	omitted, omitNil := false, false

	for tok := range strings.SplitSeq(tag, ",") {
		if tok == "" || strings.Contains(tok, "|") {
			continue
		}

		tok = strings.NewReplacer("0x2C", ",", "0x7C", "|").Replace(tok)

		switch tok {
		case "dive":
			container = cur
			cur.elem = &ruleSet{}
			cur = cur.elem
			omitted, omitNil = false, false
		case "keys":
			container.keys = &ruleSet{}
			cur = container.keys
		case "endkeys":
			cur = container.elem
		case "omitempty", "omitzero":
			omitted = true
			// go-playground skips only the rules after it, so the zero value passes only when none came before.
			cur.omitted = len(cur.rules) == 0
		case "omitnil":
			// It skips only a nil value, which a string or a number never is.
			omitNil = true
		case "required":
			switch {
			case omitted:
			case omitNil:
				cur.requiredUnlessNilable = true
			default:
				cur.required = true
			}
		default:
			name, param, _ := strings.Cut(tok, "=")
			cur.rules = append(cur.rules, rule{name: name, param: param})
		}
	}

	return root
}

// kind is what a validate rule measures on a value.
type kind int

const (
	kindOther kind = iota
	kindString
	kindBytes
	kindArray
	kindMap
	kindNumber
)

// kindOf returns what rules measure on a value of type t. A []byte is its own kind: openapi3gen describes it as a
// base64 string, whose length isn't the byte count the validator measures, so no rule maps for it.
func kindOf(t reflect.Type) kind {
	t = deref(t)

	switch t.Kind() { //nolint:exhaustive // Every other kind has no mapped rule.
	case reflect.String:
		return kindString
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return kindBytes
		}

		return kindArray
	case reflect.Map:
		return kindMap
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return kindNumber
	default:
		return kindOther
	}
}

// applyRules puts the keywords rs maps to on schema, a value of type t, and the element and key rules on its items,
// additional properties and property names, reporting whether it put any on schema itself. A rule without a
// counterpart for t is skipped.
func applyRules(schema *openapi3.Schema, t reflect.Type, rs ruleSet) bool {
	k := kindOf(t)
	constrained := false

	for _, r := range rs.rules {
		constrained = applyRule(schema, k, r) || constrained
	}

	if k == kindMap && rs.keys != nil {
		keys := &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeString}}
		applyRules(keys, deref(t).Key(), *rs.keys)
		schema.PropertyNames = openapi3.NewSchemaRef("", keys)
	}

	if rs.elem == nil {
		return constrained
	}

	var elem *openapi3.SchemaRef

	switch k { //nolint:exhaustive // Only collections have elements.
	case kindArray:
		elem = schema.Items
	case kindMap:
		elem = schema.AdditionalProperties.Schema
	}

	if elem != nil && !isComponent(elem) && elem.Value != nil {
		applyRules(elem.Value, deref(t).Elem(), *rs.elem)
	}

	return constrained
}

// applyRule puts the keyword r maps to for a value of kind k on schema, reporting whether it put one.
func applyRule(schema *openapi3.Schema, k kind, r rule) bool {
	switch r.name {
	case "min", "gte":
		return bound(schema, k, r.param, 0, lower)
	case "max", "lte":
		return bound(schema, k, r.param, 0, upper)
	case "len":
		return bound(schema, k, r.param, 0, lower) && bound(schema, k, r.param, 0, upper)
	case "gt":
		return bound(schema, k, r.param, 1, lower)
	case "lt":
		return bound(schema, k, r.param, -1, upper)
	case "oneof":
		return enum(schema, k, r.param)
	case "datetime":
		return datetime(schema, k, r.param)
	default:
		format, ok := formats(r.name)

		if ok && k == kindString {
			schema.Format = format
		}

		return ok && k == kindString
	}
}

// datetime sets the format a datetime layout maps to on schema, a value of kind k, reporting whether there is one.
func datetime(schema *openapi3.Schema, k kind, layout string) bool {
	if k != kindString {
		return false
	}

	switch layout {
	case "2006-01-02T15:04:05Z07:00":
		schema.Format = "date-time"
	case "2006-01-02":
		schema.Format = "date"
	default:
		return false
	}

	return true
}

// side is which end of a range a bound sets.
type side bool

const (
	lower side = false
	upper side = true
)

// bound sets the lower or upper bound param gives on schema, a value of kind k: a length or count shifted by offset
// for an exclusive bound, or for a number an inclusive bound, or with a non-zero offset an exclusive one. A missing or
// malformed param, such as a time bound without one, sets nothing. It reports whether it set a bound.
func bound(schema *openapi3.Schema, k kind, param string, offset int, s side) bool {
	if k == kindNumber {
		n, ok := finite(param)

		if !ok {
			return false
		}

		switch {
		case offset != 0 && s == lower:
			schema.ExclusiveMin = openapi3.ExclusiveBound{Value: &n}
		case offset != 0:
			schema.ExclusiveMax = openapi3.ExclusiveBound{Value: &n}
		case s == lower:
			schema.Min = &n
		default:
			schema.Max = &n
		}

		return true
	}

	n, err := strconv.ParseInt(param, 10, 64)
	if err != nil {
		return false
	}

	n += int64(offset)

	if n < 0 {
		return false
	}

	v := uint64(n)

	switch {
	case k == kindString && s == lower:
		schema.MinLength = v
	case k == kindString:
		schema.MaxLength = &v
	case k == kindArray && s == lower:
		schema.MinItems = v
	case k == kindArray:
		schema.MaxItems = &v
	case k == kindMap && s == lower:
		schema.MinProps = v
	case k == kindMap:
		schema.MaxProps = &v
	default:
		return false
	}

	return true
}

// enum sets schema's enum to oneof's values: strings for a string, and numbers for a number when every value is one.
// It reports whether it set one.
func enum(schema *openapi3.Schema, k kind, param string) bool {
	values := oneofValues(param)

	switch k { //nolint:exhaustive // Only strings and numbers map oneof.
	case kindString:
		schema.Enum = make([]any, 0, len(values))

		for _, v := range values {
			schema.Enum = append(schema.Enum, v)
		}

		return true
	case kindNumber:
		enum := make([]any, 0, len(values))

		for _, v := range values {
			n, ok := finite(v)

			if !ok {
				return false
			}

			enum = append(enum, n)
		}

		schema.Enum = enum

		return true
	default:
		return false
	}
}

// finite parses s as a finite number, which JSON can hold, reporting false for anything else.
func finite(s string) (float64, bool) {
	n, err := strconv.ParseFloat(s, 64)

	return n, err == nil && !math.IsInf(n, 0) && !math.IsNaN(n)
}

// oneofValues splits oneof's parameter at spaces, keeping a value in single quotes whole, without its quotes.
func oneofValues(param string) []string {
	var (
		values []string
		cur    strings.Builder
		quoted bool
		inside bool
	)

	for _, r := range param {
		switch {
		case r == '\'':
			quoted = !quoted
			inside = true
		case r == ' ' && !quoted:
			if inside {
				values = append(values, cur.String())
			}

			cur.Reset()

			inside = false
		default:
			cur.WriteRune(r)

			inside = true
		}
	}

	if inside {
		values = append(values, cur.String())
	}

	return values
}
