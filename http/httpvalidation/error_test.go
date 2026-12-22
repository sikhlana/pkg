package httpvalidation_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpproblem"
	"go.saifmahmud.name/pkg/http/httpvalidation"
)

var (
	_ httpproblem.StatusCoder = (*httpvalidation.Error)(nil)
	_ httpproblem.Coder       = (*httpvalidation.Error)(nil)
	_ httpproblem.Extender    = (*httpvalidation.Error)(nil)
)

func TestErrorRendersAsProblem(t *testing.T) {
	type order struct {
		Name string `json:"name" validate:"required"`
		Qty  int    `json:"qty"  validate:"gte=1"`
	}

	err := newStructValidator(t).Validate(t.Context(), order{})

	rec, p := writeProblem(t, err)

	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Equal(t, http.StatusUnprocessableEntity, p.Status)
	assert.Equal(t, "validation_failed", p.Code)
	assert.Nil(t, p.Detail)
	assert.Equal(t, []httpvalidation.FieldError{
		{Path: path("name"), In: "body", Rule: "required"},
		{Path: path("qty"), In: "body", Rule: "gte", Param: "1"},
	}, p.Errors)
}

func TestErrorLeavesOutEmptyMembers(t *testing.T) {
	b, err := json.Marshal(httpvalidation.FieldError{In: "body", Rule: "required"})

	require.NoError(t, err)
	assert.JSONEq(t, `{"in":"body","rule":"required"}`, string(b))

	b, err = json.Marshal(httpvalidation.FieldError{
		Path: path("tenantId"), In: "body", Rule: "string.min_len", Param: "3",
	})

	require.NoError(t, err)
	assert.JSONEq(t, `{"path":["tenantId"],"in":"body","rule":"string.min_len","param":"3"}`, string(b))
}

func TestErrorMessage(t *testing.T) {
	err := &httpvalidation.Error{Fields: []httpvalidation.FieldError{
		{Path: path("items", 1, "qty"), In: "body", Rule: "gte", Param: "1"},
		{Path: path("name"), In: "body", Rule: "required"},
		{In: "body", Rule: "dates"},
	}}

	assert.Equal(t, "validation failed: items.1.qty: fails gte; name: fails required; fails dates", err.Error())
}
