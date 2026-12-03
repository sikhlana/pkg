package httpnegotiation_test

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpnegotiation"
)

func TestErrStatusCodes(t *testing.T) {
	cause := errors.New("cause")

	for _, tt := range []struct {
		err    error
		status int
	}{
		{err: httpnegotiation.ErrMalformedBody, status: http.StatusBadRequest},
		{err: httpnegotiation.ErrUnsupportedMediaType, status: http.StatusUnsupportedMediaType},
		{err: httpnegotiation.ErrNotAcceptable, status: http.StatusNotAcceptable},
	} {
		t.Run(tt.err.Error(), func(t *testing.T) {
			err := fmt.Errorf("binding: %w", fmt.Errorf("%w: %w", tt.err, cause))

			require.ErrorIs(t, err, tt.err)
			require.ErrorIs(t, err, cause)
			assert.Equal(t, tt.status, statusCode(err))
		})
	}
}

func TestErrDuplicateMediaTypeHasNoStatus(t *testing.T) {
	assert.Zero(t, statusCode(httpnegotiation.ErrDuplicateMediaType))
}
