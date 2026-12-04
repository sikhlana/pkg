package protobuf_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpvalidation"
	"github.com/sikhlana/pkg/http/httpvalidation/protobuf"
)

//go:generate sh -c "cd testdata && buf generate && mv gen/httpvalidation/test/v1/messages.pb.go ../messages_test.go && rm -r gen"

// valid returns a CreateOrderRequest passing every constraint.
func valid() *CreateOrderRequest {
	return &CreateOrderRequest{
		TenantId:     "acme",
		Contact:      &CreateOrderRequest_Email{Email: "a@example.com"},
		StartsAt:     1,
		EndsAt:       2,
		Status:       "open",
		Accepted:     true,
		Owner:        "ops",
		ContactEmail: "ops@example.com",
	}
}

// newValidator builds a Validator, failing the test on an error.
func newValidator(t *testing.T) *protobuf.Validator {
	t.Helper()

	v, err := protobuf.NewValidator()
	require.NoError(t, err)

	return v
}

// fields validates m and returns the entries of the failure, which must be an *httpvalidation.Error.
func fields(t *testing.T, m *CreateOrderRequest) []httpvalidation.FieldError {
	t.Helper()

	verr, ok := errors.AsType[*httpvalidation.Error](newValidator(t).Validate(t.Context(), m))
	require.True(t, ok, "want *httpvalidation.Error")

	return verr.Fields
}

// failure returns the entries of err, which must be an *httpvalidation.Error.
func failure(t *testing.T, err error) []httpvalidation.FieldError {
	t.Helper()

	verr, ok := errors.AsType[*httpvalidation.Error](err)
	require.True(t, ok, "want *httpvalidation.Error, got %v", err)

	return verr.Fields
}
