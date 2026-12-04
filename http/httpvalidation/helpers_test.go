package httpvalidation_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpproblem"
	"github.com/sikhlana/pkg/http/httpvalidation"
)

// newStructValidator builds a StructValidator from rules, failing the test on an error.
func newStructValidator(t *testing.T, rules ...httpvalidation.Rule) *httpvalidation.StructValidator {
	t.Helper()

	v, err := httpvalidation.NewStructValidator(rules...)
	require.NoError(t, err)

	return v
}

// fields validates v with a StructValidator built from rules and returns the entries of the failure, which must be
// an *httpvalidation.Error.
func fields(t *testing.T, v any, rules ...httpvalidation.Rule) []httpvalidation.FieldError {
	t.Helper()

	return failure(t, newStructValidator(t, rules...).Validate(t.Context(), v))
}

// failure returns the entries of err, which must be an *httpvalidation.Error.
func failure(t *testing.T, err error) []httpvalidation.FieldError {
	t.Helper()

	verr, ok := errors.AsType[*httpvalidation.Error](err)
	require.True(t, ok, "want *httpvalidation.Error, got %v", err)

	return verr.Fields
}

// problem is the JSON a validation problem is written as.
type problem struct {
	Code   string                      `json:"code"`
	Status int                         `json:"status"`
	Detail *string                     `json:"detail"`
	Errors []httpvalidation.FieldError `json:"errors"`
}

// writeProblem writes err as a problem through httpproblem and returns the response and its decoded body.
func writeProblem(t *testing.T, err error) (*httptest.ResponseRecorder, problem) {
	t.Helper()

	rec := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/orders", http.NoBody)

	httpproblem.NewWriter().WriteError(rec, r, err)

	var p problem

	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))

	return rec, p
}

// funcValidator is a Validator supporting every value and calling its function.
type funcValidator func(ctx context.Context, v any) error

func (funcValidator) Supports(any) bool {
	return true
}

func (f funcValidator) Validate(ctx context.Context, v any) error {
	return f(ctx, v)
}

// ptrValidator is a Validator with a pointer receiver, so a nil *ptrValidator is a nil pointer behind the interface.
type ptrValidator struct{}

func (*ptrValidator) Supports(any) bool {
	return true
}

func (*ptrValidator) Validate(context.Context, any) error {
	return nil
}

// failing returns a Validator failing every value with an entry for each field, named field and failing rule, or one
// without a field when none is given.
func failing(rule string, fields ...string) httpvalidation.Validator {
	return funcValidator(func(context.Context, any) error {
		if len(fields) == 0 {
			return &httpvalidation.Error{Fields: []httpvalidation.FieldError{{In: "body", Rule: rule}}}
		}

		entries := make([]httpvalidation.FieldError, 0, len(fields))

		for _, f := range fields {
			entries = append(entries, httpvalidation.FieldError{Field: f, In: "body", Rule: rule})
		}

		return &httpvalidation.Error{Fields: entries}
	})
}

// declining is a Validator supporting nothing, recording whether it was asked to validate.
type declining struct {
	called *bool
}

func (declining) Supports(any) bool {
	return false
}

func (d declining) Validate(context.Context, any) error {
	*d.called = true

	return nil
}
