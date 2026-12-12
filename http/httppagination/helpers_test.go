package httppagination_test

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/crypt"
	"go.saifmahmud.name/pkg/http/httppagination"
	"go.saifmahmud.name/pkg/http/httpproblem"
)

// validate checks v's validate tags as http/httpvalidation's struct validator does, on go-playground/validator, naming
// each field by its query tag.
func validate(v any) error {
	val := validator.New(validator.WithRequiredStructEnabled())

	val.RegisterTagNameFunc(func(f reflect.StructField) string {
		if name, _, _ := strings.Cut(f.Tag.Get("query"), ","); name != "" {
			return name
		}

		return f.Name
	})

	return val.Struct(v)
}

// failure returns the one rule err reports as failing: the field's name, the rule and its param.
func failure(t *testing.T, err error) (string, string, string) {
	t.Helper()

	errs, ok := errors.AsType[validator.ValidationErrors](err)
	require.True(t, ok, "not a validation failure: %v", err)
	require.Len(t, errs, 1)

	return errs[0].Field(), errs[0].Tag(), errs[0].Param()
}

// intParam returns r's query parameter name parsed as an int, nil when r doesn't send it, as a binder fills a pointer
// field.
func intParam(r *http.Request, name string) (*int, error) {
	query := r.URL.Query()

	if !query.Has(name) {
		return nil, nil //nolint:nilnil // An absent parameter is a nil pointer, not an error.
	}

	n, err := strconv.Atoi(query.Get(name))
	if err != nil {
		return nil, err
	}

	return &n, nil
}

// parseOffset fills an OffsetQuery from r's query by hand, as a binder would.
func parseOffset(r *http.Request) (httppagination.OffsetQuery, error) {
	page, err := intParam(r, "page")
	if err != nil {
		return httppagination.OffsetQuery{}, err
	}

	perPage, err := intParam(r, "per_page")
	if err != nil {
		return httppagination.OffsetQuery{}, err
	}

	return httppagination.OffsetQuery{Page: page, PerPage: perPage}, nil
}

// parseCursor fills a CursorQuery from r's query by hand, as a binder would.
func parseCursor(r *http.Request) (httppagination.CursorQuery, error) {
	perPage, err := intParam(r, "per_page")
	if err != nil {
		return httppagination.CursorQuery{}, err
	}

	return httppagination.CursorQuery{Cursor: r.URL.Query().Get("cursor"), PerPage: perPage}, nil
}

// newRequest returns a GET for target.
func newRequest(t *testing.T, target string) *http.Request {
	t.Helper()

	return httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
}

// render writes err as a problem through http/httpproblem, as a router does, and returns the response.
func render(t *testing.T, err error) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()

	httpproblem.NewWriter().WriteError(rec, newRequest(t, "/orders"), err)

	return rec
}

// problem is the part of a problem response the tests check.
type problem struct {
	Status int          `json:"status"`
	Code   string       `json:"code"`
	Errors []fieldEntry `json:"errors"`
}

// fieldEntry is one entry of a problem's errors member, with every key httpvalidation may send.
type fieldEntry struct {
	Field   string `json:"field"`
	In      string `json:"in"`
	Rule    string `json:"rule"`
	Param   string `json:"param"`
	Message string `json:"message"`
}

// decodeProblem decodes rec's body as a problem, checking its media type.
func decodeProblem(t *testing.T, rec *httptest.ResponseRecorder) problem {
	t.Helper()

	require.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))

	var p problem

	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))

	return p
}

// linksOf returns the targets of the Link header h holds, by relation.
func linksOf(t *testing.T, h http.Header) map[string]string {
	t.Helper()

	links := map[string]string{}
	header := h.Get(httppagination.HeaderLink)

	if header == "" {
		return links
	}

	for link := range strings.SplitSeq(header, ", ") {
		target, rel, ok := strings.Cut(link, `>; rel="`)
		require.True(t, ok, "malformed link %q", link)

		links[strings.TrimSuffix(rel, `"`)] = strings.TrimPrefix(target, "<")
	}

	return links
}

// key returns a 32-byte signing key made of c.
func key(c string) string {
	return strings.Repeat(c, 32)
}

// literals returns keys as literal config values.
func literals(keys ...string) []configvalue.Bytes {
	values := make([]configvalue.Bytes, len(keys))

	for i, k := range keys {
		values[i] = configvalue.Literal([]byte(k))
	}

	return values
}

// newKeyring builds a crypt keyring over the literal keys, the first signing.
func newKeyring(t *testing.T, keys ...string) *crypt.Keyring {
	t.Helper()

	k, err := crypt.New(crypt.Params{
		Config: crypt.Config{Keys: literals(keys...)},
		Logger: slog.New(slog.DiscardHandler),
	})
	require.NoError(t, err)

	return k
}

// scope is the listing the tests' cursors are bound to.
const scope = "/orders?status=open"

// encode signs a cursor at id with k for scope, failing the test on an error.
func encode(t *testing.T, k *crypt.Keyring, id int) string {
	t.Helper()

	text, err := httppagination.EncodeCursor(t.Context(), k, scope, httppagination.Cursor[orderKey]{Key: at(id)})
	require.NoError(t, err)

	return text
}

// accepts reports whether k verifies text as a cursor for scope.
func accepts(t *testing.T, k *crypt.Keyring, text string) bool {
	t.Helper()

	_, err := httppagination.DecodeCursor[orderKey](t.Context(), k, scope, text)

	return err == nil
}

// orderKey is the tests' cursor key type: a listing sorted by creation time, then ID.
type orderKey struct {
	CreatedAt time.Time `json:"created_at"`
	ID        int       `json:"id"`
}

// at returns the key of the order with id, created id minutes after a fixed time.
func at(id int) orderKey {
	return orderKey{CreatedAt: time.Date(2026, 12, 5, 0, id, 0, 0, time.UTC), ID: id}
}

// rawErrors returns the problem in rec's errors member as JSON, as sent.
func rawErrors(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()

	var members map[string]json.RawMessage

	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &members))

	return string(members["errors"])
}
