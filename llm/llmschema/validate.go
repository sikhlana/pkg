package llmschema

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strconv"

	validator "github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// schemaURL is where Validate registers the schema with the compiler. Every other URL goes to
// refuseLoad, so an external reference fails to compile rather than reading a file.
const schemaURL = "llmschema.json"

// refuseLoad is the compiler's loader: it loads nothing, so a $ref outside the schema itself is
// [ErrInvalidSchema].
type refuseLoad struct{}

func (refuseLoad) Load(url string) (any, error) {
	return nil, fmt.Errorf("loading %s: external references aren't loaded", url)
}

// Validate checks an answer against the full schema, including the keywords and formats [Wire]
// removed from what the model saw. The schema is a [jsonschema.Schema] pointer, or JSON text as a
// [jsontext.Value], [encoding/json.RawMessage] or []byte; any other value is marshalled
// deterministically. Known formats such as date-time are asserted, and unknown ones such as int64
// are ignored.
//
// It returns nil when the answer fits. One that doesn't, repeats a member name, or isn't JSON at
// all, fails with a *[ValidationError] listing every violation once, sorted by pointer then
// message, one property to a violation, so the same answer always gives the same text, meant for
// the single retry. A
// schema the validator can't compile fails with [ErrInvalidSchema] instead, never a
// ValidationError, and so does a $ref outside the schema itself, which is never loaded. The schema
// is compiled on every call.
func Validate(schema any, answer []byte) error {
	compiled, err := compile(schema)
	if err != nil {
		return err
	}

	// The validator keeps the last of a repeated member, where protojson and encoding/json/v2 refuse
	// the answer, so a repeat is a violation.
	if dup := duplicateMember(answer); dup != nil {
		return &ValidationError{Violations: []Violation{*dup}}
	}

	instance, err := validator.UnmarshalJSON(bytes.NewReader(answer))
	if err != nil {
		return &ValidationError{
			Violations: []Violation{{Pointer: "", Message: "answer isn't valid JSON: " + err.Error()}},
		}
	}

	err = compiled.Validate(instance)
	if err == nil {
		return nil
	}

	failed, ok := errors.AsType[*validator.ValidationError](err)

	if !ok {
		return fmt.Errorf("validating answer: %w", err)
	}

	printer := message.NewPrinter(language.English)

	var violations []Violation

	for _, leaf := range leaves(failed) {
		ptr := pointer("", leaf.InstanceLocation...)

		for _, k := range split(leaf.ErrorKind) {
			v := Violation{Pointer: ptr, Message: k.LocalizedString(printer)}

			if !slices.Contains(violations, v) {
				violations = append(violations, v)
			}
		}
	}

	// The validator walks objects in map order, so violations are sorted for a stable text.
	slices.SortFunc(violations, func(a, b Violation) int {
		return cmp.Or(cmp.Compare(a.Pointer, b.Pointer), cmp.Compare(a.Message, b.Message))
	})

	return &ValidationError{Violations: violations}
}

func compile(schema any) (*validator.Schema, error) {
	raw, err := toJSON(schema)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSchema, err)
	}

	doc, err := validator.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSchema, err)
	}

	c := validator.NewCompiler()
	c.UseLoader(refuseLoad{})
	c.DefaultDraft(validator.Draft2020)
	c.AssertFormat()

	if err = c.AddResource(schemaURL, doc); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSchema, err)
	}

	compiled, err := c.Compile(schemaURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSchema, err)
	}

	return compiled, nil
}

// leaves flattens a validation error tree to its leaves. Under an anyOf or oneOf with a null
// branch, the null branch's "want null" leaf is dropped when another branch has leaves, so a
// too-long optional string reports its length, not that it should have been null.
func leaves(e *validator.ValidationError) []*validator.ValidationError {
	if len(e.Causes) == 0 {
		return []*validator.ValidationError{e}
	}

	branches := make([][]*validator.ValidationError, len(e.Causes))

	for i, cause := range e.Causes {
		branches[i] = leaves(cause)
	}

	if nullableKind(e.ErrorKind) && len(branches) > 1 {
		others := slices.DeleteFunc(slices.Clone(branches), wantsNull)

		if len(others) > 0 {
			branches = others
		}
	}

	return slices.Concat(branches...)
}

func wantsNull(branch []*validator.ValidationError) bool {
	if len(branch) != 1 {
		return false
	}

	t, ok := branch[0].ErrorKind.(*kind.Type)

	return ok && slices.Equal(t.Want, []string{typeNull})
}

// nullableKind reports the error kinds of the keywords a nullable wrapper uses.
func nullableKind(k validator.ErrorKind) bool {
	switch k.(type) {
	case *kind.AnyOf, *kind.OneOf:
		return true
	default:
		return false
	}
}

// split turns a kind naming several properties into one kind per property, in name order, and
// sorts the names a kind lists against one property, so a violation's text doesn't depend on the
// validator's map order.
func split(k validator.ErrorKind) []validator.ErrorKind {
	switch k := k.(type) {
	case *kind.Required:
		out := make([]validator.ErrorKind, 0, len(k.Missing))

		for _, name := range slices.Sorted(slices.Values(k.Missing)) {
			out = append(out, &kind.Required{Missing: []string{name}})
		}

		return out
	case *kind.AdditionalProperties:
		out := make([]validator.ErrorKind, 0, len(k.Properties))

		for _, name := range slices.Sorted(slices.Values(k.Properties)) {
			out = append(out, &kind.AdditionalProperties{Properties: []string{name}})
		}

		return out
	case *kind.DependentRequired:
		return []validator.ErrorKind{
			&kind.DependentRequired{Prop: k.Prop, Missing: slices.Sorted(slices.Values(k.Missing))},
		}
	case *kind.Dependency:
		return []validator.ErrorKind{&kind.Dependency{Prop: k.Prop, Missing: slices.Sorted(slices.Values(k.Missing))}}
	default:
		return []validator.ErrorKind{k}
	}
}

// duplicateMember returns a violation at the first member name repeated in an object of answer, or
// nil when there's none. Other syntax errors are left to the validator's own decoding.
func duplicateMember(answer []byte) *Violation {
	d := jsontext.NewDecoder(bytes.NewReader(answer))

	for {
		_, err := d.ReadToken()
		if err == nil {
			continue
		}

		syntax, ok := errors.AsType[*jsontext.SyntacticError](err)

		if !ok || !errors.Is(syntax.Err, jsontext.ErrDuplicateName) {
			return nil
		}

		return &Violation{
			Pointer: string(syntax.JSONPointer),
			Message: "duplicate member name " + strconv.Quote(syntax.JSONPointer.LastToken()),
		}
	}
}
