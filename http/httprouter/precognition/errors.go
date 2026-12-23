package precognition

import (
	"errors"
	"fmt"
	"net/http"
)

// ErrInvalidValidateOnly is a Precognition-Validate-Only pattern that isn't a dot or bracket path, such as one with an
// empty segment or an unclosed bracket. The error a precognitive request fails with renders through http/httpproblem as
// a 400 problem with code invalid_validate_only, its detail naming the pattern, and carries the pattern.
var ErrInvalidValidateOnly = errors.New("invalid precognition-validate-only pattern")

// validateOnlyError is a Precognition-Validate-Only pattern that isn't a path. It matches [ErrInvalidValidateOnly].
type validateOnlyError struct {
	pattern string
}

// Error returns ErrInvalidValidateOnly's message and the pattern.
func (e *validateOnlyError) Error() string {
	return fmt.Sprintf("%s: %q", ErrInvalidValidateOnly, e.pattern)
}

// StatusCode returns 400: the client sent the pattern.
func (*validateOnlyError) StatusCode() int {
	return http.StatusBadRequest
}

// Code returns invalid_validate_only.
func (*validateOnlyError) Code() string {
	return "invalid_validate_only"
}

// Detail names the pattern, so the client can find its mistake.
func (e *validateOnlyError) Detail() string {
	return fmt.Sprintf("Precognition-Validate-Only pattern %q isn't a dot or bracket path", e.pattern)
}

// Unwrap returns ErrInvalidValidateOnly.
func (*validateOnlyError) Unwrap() error {
	return ErrInvalidValidateOnly
}
