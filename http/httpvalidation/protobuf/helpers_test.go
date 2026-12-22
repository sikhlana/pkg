package protobuf_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpvalidation"
	"go.saifmahmud.name/pkg/http/httpvalidation/protobuf"
)

//go:generate sh -c "cd testdata && buf generate && mv gen/httpvalidation/test/v1/messages.pb.go ../messages_test.go && rm -r gen"

// path builds an [httpvalidation.Path] from its segments: a string as a name and an int as an index.
func path(segments ...any) httpvalidation.Path {
	p := make(httpvalidation.Path, 0, len(segments))

	for _, s := range segments {
		switch s := s.(type) {
		case string:
			p = append(p, httpvalidation.NameSegment(s))
		case int:
			p = append(p, httpvalidation.IndexSegment(s))
		default:
			panic(fmt.Sprintf("path: segment %v is neither a string nor an int", s))
		}
	}

	return p
}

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
