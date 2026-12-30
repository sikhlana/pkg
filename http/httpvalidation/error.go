package httpvalidation

import (
	"net/http"
	"strings"
)

// Error is a validation failure: one or more values the client sent broke a rule. It renders through
// http/httpproblem as a 422 problem with code validation_failed and an errors member listing [Error.Fields]. Its
// message lists the failing fields' paths in dot form, for logs and spans; a client never sees it.
type Error struct {
	// Fields holds one entry per failing rule.
	Fields []FieldError
}

// Error lists the failing fields and the rules they fail.
func (e *Error) Error() string {
	var b strings.Builder

	b.WriteString("validation failed")

	for i, f := range e.Fields {
		if i == 0 {
			b.WriteString(": ")
		} else {
			b.WriteString("; ")
		}

		if len(f.Path) > 0 {
			b.WriteString(f.Path.String())
			b.WriteString(": ")
		}

		b.WriteString("fails ")
		b.WriteString(f.Rule)
	}

	return b.String()
}

// StatusCode returns 422, the status a validation failure renders with.
func (e *Error) StatusCode() int {
	return http.StatusUnprocessableEntity
}

// Code returns validation_failed, the problem code clients switch on.
func (e *Error) Code() string {
	return "validation_failed"
}

// Extensions returns the problem's errors member, holding Fields.
func (e *Error) Extensions() map[string]any {
	return map[string]any{"errors": e.Fields}
}

// FieldError is one failing rule. It carries no message: a client translates [FieldError.Rule] and [FieldError.Param]
// in the user's language.
type FieldError struct {
	// Path is the failing field's full path from the validated value, each segment named as the client's encoding
	// names it, such as ["items", 1, "qty"]. Empty, and left out of the encoding, for a rule on the value as a whole.
	Path Path `json:"path,omitempty"`

	// In is where the field came from: body, path, query, form or header.
	In string `json:"in"`

	// Rule is the failing rule's name, such as required or string.min_len, or every alternative of an or-group with its
	// parameter, such as eq=0|min=8.
	Rule string `json:"rule"`

	// Param is the rule's parameter, such as 1 for gte=1. Left out of the encoding when the rule has none or is an
	// or-group.
	Param string `json:"param,omitempty"`
}
