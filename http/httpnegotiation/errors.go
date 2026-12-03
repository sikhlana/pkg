package httpnegotiation

import (
	"errors"
	"net/http"
)

// statusError is a sentinel carrying the HTTP status a client should get for it.
type statusError struct {
	msg  string
	code int
}

// Error returns the sentinel's message.
func (e *statusError) Error() string {
	return e.msg
}

// StatusCode returns the HTTP status the error renders with.
func (e *statusError) StatusCode() int {
	return e.code
}

var (
	// ErrMalformedBody is a request body its codec couldn't decode. It carries StatusCode 400 and wraps the
	// decoder's error.
	ErrMalformedBody error = &statusError{msg: "malformed body", code: http.StatusBadRequest}

	// ErrUnsupportedMediaType is a request body whose codec doesn't support the target it's bound into. It carries
	// StatusCode 415 and the media type.
	ErrUnsupportedMediaType error = &statusError{msg: "unsupported media type", code: http.StatusUnsupportedMediaType}

	// ErrNotAcceptable is a request whose Accept header matches no codec able to encode the response, or can't be
	// parsed. It carries StatusCode 406 and the Accept header.
	ErrNotAcceptable error = &statusError{msg: "not acceptable", code: http.StatusNotAcceptable}

	// ErrDuplicateMediaType is two codecs claiming the same media type, a built-in one included. It carries the
	// media type.
	ErrDuplicateMediaType = errors.New("duplicate media type")
)
