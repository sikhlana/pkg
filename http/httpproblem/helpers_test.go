package httpproblem_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// errBase is the error the test errors wrap when a scenario needs nothing beneath them.
var errBase = errors.New("db password rejected")

// wrapper is the chain link every test error embeds.
type wrapper struct {
	next error
}

func (w wrapper) Error() string {
	return "shaped: " + w.next.Error()
}

func (w wrapper) Unwrap() error {
	return w.next
}

type statusError struct {
	wrapper

	status int
}

func (e statusError) StatusCode() int { return e.status }

type titleError struct {
	wrapper

	title string
}

func (e titleError) Title() string { return e.title }

type detailError struct {
	wrapper

	detail string
}

func (e detailError) Detail() string { return e.detail }

type typeError struct {
	wrapper

	typ string
}

func (e typeError) Type() string { return e.typ }

type codeError struct {
	wrapper

	code string
}

func (e codeError) Code() string { return e.code }

type instanceError struct {
	wrapper

	instance string
}

func (e instanceError) Instance() string { return e.instance }

type extError struct {
	wrapper

	ext map[string]any
}

func (e extError) Extensions() map[string]any { return e.ext }

type headerError struct {
	wrapper

	header http.Header
}

func (e headerError) Header() http.Header { return e.header }

func withStatus(status int, next error) error {
	return statusError{wrapper{next}, status}
}

func withTitle(title string, next error) error {
	return titleError{wrapper{next}, title}
}

func withDetail(detail string, next error) error {
	return detailError{wrapper{next}, detail}
}

func withType(typ string, next error) error {
	return typeError{wrapper{next}, typ}
}

func withCode(code string, next error) error {
	return codeError{wrapper{next}, code}
}

func withInstance(instance string, next error) error {
	return instanceError{wrapper{next}, instance}
}

func withExtensions(ext map[string]any, next error) error {
	return extError{wrapper{next}, ext}
}

func withHeader(header http.Header, next error) error {
	return headerError{wrapper{next}, header}
}

// request returns a GET request for target, carrying t's context.
func request(t *testing.T, target string) *http.Request {
	t.Helper()

	return httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody)
}

// decode decodes a problem body into its members.
func decode(t *testing.T, body []byte) map[string]any {
	t.Helper()

	var members map[string]any

	require.NoError(t, json.Unmarshal(body, &members))

	return members
}
