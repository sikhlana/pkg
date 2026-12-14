package llmschema

import (
	"errors"
	"strconv"
	"strings"
)

var (
	// ErrOpenObject reports a node strict mode can't close without changing its meaning: a map,
	// patternProperties, an any value, an empty subschema, an object with neither properties nor
	// additionalProperties false, or an array with no item schema. The error names its JSON Pointer.
	ErrOpenObject = errors.New("open object")

	// ErrRecursiveType reports a Go type that refers to itself, directly or through other types.
	// The error names the type.
	ErrRecursiveType = errors.New("recursive type")

	// ErrCustomMarshaler reports a Go type that writes its own JSON through a MarshalJSON or
	// MarshalJSONTo method, with no JSONSchema or JSONSchemaAlias method to say what that JSON looks
	// like, so its fields would describe an answer it never produces. The error names the type.
	ErrCustomMarshaler = errors.New("type marshals its own JSON")

	// ErrUnknownPath reports a path given to [SetEnum] or [Describe] that names no property. The
	// schema is left unchanged.
	ErrUnknownPath = errors.New("unknown path")

	// ErrNotString reports enum values given to [SetEnum] for a property whose values, after array
	// items and the non-null branch, aren't strings. The schema is left unchanged.
	ErrNotString = errors.New("property isn't a string")

	// ErrUnknownProvider reports a provider [Wire] has no policy for.
	ErrUnknownProvider = errors.New("unknown provider")

	// ErrRootNotObject reports a schema given to [Wire] whose root isn't an object.
	ErrRootNotObject = errors.New("root isn't an object")

	// ErrUnsupportedKeyword reports a keyword outside llmschema's allowlist, at build time or in
	// [Wire]; a $ref, anyOf or oneOf beside properties, which the strict pass can't close, or in a Go
	// type's schema any $ref or nested $defs, which would dangle; or a false fragment, or a reference
	// or definitions keyword anywhere in one, given to [Object]. The error names the JSON Pointer.
	ErrUnsupportedKeyword = errors.New("unsupported keyword")

	// ErrOneOfWithAnyOf reports a node holding both oneOf and anyOf, which neither the strict pass
	// nor a wire form can express once oneOf becomes anyOf. The error names the node's JSON Pointer.
	ErrOneOfWithAnyOf = errors.New("oneOf beside anyOf")

	// ErrAnyOfWithSiblings reports a node holding anyOf, or oneOf, beside type or properties, which
	// anthropic refuses. The error names the node's JSON Pointer.
	ErrAnyOfWithSiblings = errors.New("anyOf beside type or properties")

	// ErrInvalidSchema reports a schema [Validate] can't compile: a programming error, never one
	// to send back to the model.
	ErrInvalidSchema = errors.New("invalid schema")
)

// ValidationError lists every way an answer fails its schema. Its Error text, one violation per
// line, is meant to go back to the model as the single retry.
type ValidationError struct {
	// Violations holds each violation once, sorted by Pointer then Message.
	Violations []Violation
}

// Violation is one way an answer fails its schema.
type Violation struct {
	// Pointer is the RFC 6901 JSON Pointer of the failing value in the answer, "" for the root.
	Pointer string

	// Message says what is wrong with the value.
	Message string
}

// Error lists the violations one per line, each as its quoted pointer and its message.
func (e *ValidationError) Error() string {
	lines := make([]string, len(e.Violations))

	for i, v := range e.Violations {
		lines[i] = "at " + strconv.Quote(v.Pointer) + ": " + v.Message
	}

	return strings.Join(lines, "\n")
}
