package httproutertest

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpproblem"
	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// Decode decodes rec's body into target through the first app codec, in chain order, claiming its Content-Type's
// media type that can decode into target. A media type no codec claims, one whose claiming codecs can't decode into
// target, and a body that doesn't decode each fail t, showing the status and the body. rec's body is left unread.
func (e *Env) Decode(t testing.TB, rec *httptest.ResponseRecorder, target any) {
	t.Helper()

	contentType := rec.Header().Get("Content-Type")
	require.NotEmptyf(
		t,
		contentType,
		"httproutertest: server %q: response has no content type (%s)",
		e.name,
		describe(rec),
	)

	mt, ok := bareMediaType(contentType)
	require.Truef(t, ok, "httproutertest: server %q: response content type %q is malformed (%s)",
		e.name, contentType, describe(rec))

	claimed := false

	for _, c := range e.codecs {
		if !claims(c, mt) {
			continue
		}

		claimed = true

		if c.CanDecode(target) {
			require.NoErrorf(t, c.Decode(bytes.NewReader(rec.Body.Bytes()), target),
				"httproutertest: server %q: decoding a %s response into %T (%s)", e.name, mt, target, describe(rec))

			return
		}
	}

	require.Truef(
		t,
		claimed,
		"httproutertest: server %q: no codec claims a %s response (%s)",
		e.name,
		mt,
		describe(rec),
	)
	require.Failf(t, "no codec can decode the response",
		"httproutertest: server %q: no codec claiming %s can decode into %T (%s)", e.name, mt, target, describe(rec))
}

// Problem checks rec is an application/problem+json response and returns its problem, decoded by
// httpproblem.Details.UnmarshalJSON: extension members come back as encoding/json decodes them into any. Any other
// response fails t, showing the status and the body.
func (e *Env) Problem(t testing.TB, rec *httptest.ResponseRecorder) httpproblem.Details {
	t.Helper()

	mt, _ := bareMediaType(rec.Header().Get("Content-Type"))
	require.Equalf(t, httpproblem.ContentType, mt, "httproutertest: server %q: response isn't a problem (%s)",
		e.name, describe(rec))

	var d httpproblem.Details

	require.NoErrorf(t, json.Unmarshal(rec.Body.Bytes(), &d), "httproutertest: server %q: decoding the problem (%s)",
		e.name, describe(rec))

	return d
}

// ValidationErrors checks rec is a problem with code validation_failed and an errors member that isn't null, as
// httpvalidation renders one, and returns the member's entries as [httpvalidation.FieldError] values, each path
// segment keeping its kind, a name or an index. Any other response fails t, showing the status and the body.
func (e *Env) ValidationErrors(t testing.TB, rec *httptest.ResponseRecorder) []httpvalidation.FieldError {
	t.Helper()

	p := e.Problem(t, rec)
	require.Equalf(t, "validation_failed", p.Code, "httproutertest: server %q: problem isn't a validation failure (%s)",
		e.name, describe(rec))

	errs := p.Extensions["errors"]
	require.NotNilf(
		t,
		errs,
		"httproutertest: server %q: validation problem has no errors member (%s)",
		e.name,
		describe(rec),
	)

	b, err := json.Marshal(errs)
	require.NoErrorf(t, err, "httproutertest: server %q: re-encoding the errors member", e.name)

	var fields []httpvalidation.FieldError

	require.NoErrorf(t, json.Unmarshal(b, &fields), "httproutertest: server %q: decoding the errors member (%s)",
		e.name, describe(rec))

	return fields
}
