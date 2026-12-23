package httproutertest_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpvalidation"
	"go.saifmahmud.name/pkg/testing/httproutertest"
)

func TestDecodeThroughTheClaimingCodec(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	rec := env.Do(t, http.MethodGet, "/note", nil)
	require.Equal(t, testType, rec.Header().Get("Content-Type"))

	var n note

	env.Decode(t, rec, &n)
	assert.Equal(t, "hi", n.Text)

	var again note

	env.Decode(t, rec, &again)
	assert.Equal(t, "hi", again.Text, "decoding leaves the body unread")
}

func TestDecodeFails(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		path   string
		target any
		want   string
	}{
		"unclaimed type": {
			path: "/raw/application/xml", target: &note{}, want: "no codec claims a application/xml response",
		},
		"claimed but not decodable": {
			path: "/raw/text/plain", target: &site{}, want: "no codec claiming text/plain can decode into *httproutertest_test.site",
		},
		"decode error": {
			path: "/raw/application/x-test", target: &note{}, want: "decoding a application/x-test response into *httproutertest_test.note",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			msg := expectFailure(t, func(tb testing.TB) {
				env := httproutertest.New(tb, "api", apiApp(apiConfig{}))

				env.Decode(tb, env.Do(tb, http.MethodGet, tc.path, nil), tc.target)
			})

			assert.Contains(t, msg, tc.want)
			assert.Contains(t, msg, "status 200")
			assert.Contains(t, msg, `body "garbage"`)
		})
	}
}

func TestProblemReadsAProblem(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	p := env.Problem(t, env.Do(t, http.MethodPost, "/sites", site{Domain: "example.com"}))

	assert.Equal(t, http.StatusConflict, p.Status)
	assert.Equal(t, "site_exists", p.Code)
}

func TestProblemFailsOnAnotherResponse(t *testing.T) {
	t.Parallel()

	msg := expectFailure(t, func(tb testing.TB) {
		env := httproutertest.New(tb, "api", apiApp(apiConfig{}))

		env.Problem(tb, env.Do(tb, http.MethodGet, "/sites", nil))
	})

	assert.Contains(t, msg, "status 200")
	assert.Contains(t, msg, `a.test`)
}

func TestValidationErrorsReadsTheEntries(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	fields := env.ValidationErrors(t, env.Do(t, http.MethodPost, "/sites", site{}))

	assert.Equal(t, []httpvalidation.FieldError{
		{Path: httpvalidation.Path{httpvalidation.NameSegment("domain")}, In: "body", Rule: "required"},
	}, fields)
}

func TestValidationErrorsReadsANestedEntry(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	fields := env.ValidationErrors(
		t,
		env.Do(t, http.MethodPost, "/sites", site{Domain: "new.test", Items: []siteItem{{Qty: 1}, {Qty: 0}}}),
	)

	require.Len(t, fields, 1)
	assert.Equal(t, httpvalidation.Path{
		httpvalidation.NameSegment("items"), httpvalidation.IndexSegment(1), httpvalidation.NameSegment("qty"),
	}, fields[0].Path)

	index, isIndex := fields[0].Path[1].Index()

	assert.True(t, isIndex, "the index reads back as an index")
	assert.Equal(t, 1, index)
}

func TestValidationErrorsFailsOnAnotherProblem(t *testing.T) {
	t.Parallel()

	msg := expectFailure(t, func(tb testing.TB) {
		env := httproutertest.New(tb, "api", apiApp(apiConfig{}))

		env.ValidationErrors(tb, env.Do(tb, http.MethodPost, "/sites", site{Domain: "example.com"}))
	})

	assert.Contains(t, msg, "status 409")
	assert.Contains(t, msg, "site_exists")
}

func TestValidationErrorsFailsWithoutAnErrorsMember(t *testing.T) {
	t.Parallel()

	for name, path := range map[string]string{"absent": "/bare-validation", "null": "/null-validation"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			msg := expectFailure(t, func(tb testing.TB) {
				env := httproutertest.New(tb, "api", apiApp(apiConfig{}))

				env.ValidationErrors(tb, env.Do(tb, http.MethodGet, path, nil))
			})

			assert.Contains(t, msg, "no errors member")
			assert.Contains(t, msg, "status 422")
		})
	}
}

func TestDecodeFailsWithoutAContentType(t *testing.T) {
	t.Parallel()

	msg := expectFailure(t, func(tb testing.TB) {
		env := httproutertest.New(tb, "api", apiApp(apiConfig{}))

		env.Decode(tb, env.Do(tb, http.MethodGet, "/empty", nil), &note{})
	})

	assert.Contains(t, msg, "response has no content type")
	assert.Contains(t, msg, "status 204")
}
