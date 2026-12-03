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

// funcValidator is a Validator calling its function.
type funcValidator func(ctx context.Context, v any) error

func (f funcValidator) Validate(ctx context.Context, v any) error {
	return f(ctx, v)
}

// ptrValidator is a Validator with a pointer receiver, so a nil *ptrValidator is a nil pointer behind the interface.
type ptrValidator struct{}

func (*ptrValidator) Validate(context.Context, any) error {
	return nil
}

// failing returns a Validator failing every value with an entry for rule.
func failing(rule string) httpvalidation.Validator {
	return funcValidator(func(context.Context, any) error {
		return &httpvalidation.Error{Fields: []httpvalidation.FieldError{{In: "body", Rule: rule}}}
	})
}
