package httppagination

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

// statusError is a sentinel carrying the HTTP status and problem code a client should get for it.
type statusError struct {
	msg    string
	status int
	code   string
}

// Error returns the sentinel's message.
func (e *statusError) Error() string {
	return e.msg
}

// StatusCode returns the HTTP status the error renders with.
func (e *statusError) StatusCode() int {
	return e.status
}

// Code returns the problem code the error renders with.
func (e *statusError) Code() string {
	return e.code
}

var (
	// ErrPerPageTooLarge is a page size above the endpoint's cap. The error a request resolves to renders through
	// http/httpproblem as http/httpvalidation's failures do: a 422 problem with code validation_failed and an errors
	// member naming per_page, in query, with rule lte and the cap as its param.
	ErrPerPageTooLarge error = &statusError{
		msg:    "page size too large",
		status: http.StatusUnprocessableEntity,
		code:   codeValidationFailed,
	}

	// ErrInvalidCursor is a cursor that doesn't decode, fails its signature, has an unknown version, was issued for
	// another listing, or holds a key the endpoint's key type can't read. It renders through http/httpproblem as a
	// 400 problem with code invalid_cursor, which never says which check failed.
	ErrInvalidCursor error = &statusError{msg: "invalid cursor", status: http.StatusBadRequest, code: "invalid_cursor"}

	// ErrNoKeys is building a Signer from a Config without signing keys, which validating the Config reports under
	// keys instead.
	ErrNoKeys = errors.New("no signing keys")

	// ErrShortKey is a signing key, given as a literal or read from its file, shorter than 32 bytes. It carries the
	// key's position in the list.
	ErrShortKey = errors.New("signing key shorter than 32 bytes")
)

// codeValidationFailed is http/httpvalidation's problem code.
const codeValidationFailed = "validation_failed"

// perPageError is a page size above an endpoint's cap. It matches ErrPerPageTooLarge.
type perPageError struct {
	limit int
}

// Error returns ErrPerPageTooLarge's message and the cap.
func (e *perPageError) Error() string {
	return fmt.Sprintf("%s: cap %d", ErrPerPageTooLarge, e.limit)
}

// StatusCode returns 422.
func (*perPageError) StatusCode() int {
	return http.StatusUnprocessableEntity
}

// Code returns validation_failed.
func (*perPageError) Code() string {
	return codeValidationFailed
}

// Extensions returns the errors member, with one entry shaped like http/httpvalidation's FieldError.
func (e *perPageError) Extensions() map[string]any {
	return map[string]any{
		"errors": []fieldError{{Field: paramPerPage, In: "query", Rule: "lte", Param: strconv.Itoa(e.limit)}},
	}
}

// Unwrap returns ErrPerPageTooLarge.
func (*perPageError) Unwrap() error {
	return ErrPerPageTooLarge
}

// fieldError is one entry of a validation_failed problem's errors member, encoded as http/httpvalidation encodes its
// FieldError.
type fieldError struct {
	Field string `json:"field"`
	In    string `json:"in"`
	Rule  string `json:"rule"`
	Param string `json:"param"`
}
