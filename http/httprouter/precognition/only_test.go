package precognition_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httprouter/precognition"
	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// faulty is a validator whose every validation is a fault of its own.
type faulty struct{}

func (faulty) Supports(any) bool {
	return true
}

func (faulty) Validate(context.Context, any) error {
	return errors.New("constraint can't be evaluated")
}

func TestValidateOnly(t *testing.T) {
	for name, tc := range map[string]struct {
		body         string
		validateOnly []string
		want         []httpvalidation.FieldError
	}{
		"one field listed": {
			body:         `{"email":"nope"}`,
			validateOnly: []string{"name"},
			want:         []httpvalidation.FieldError{{Path: path("name"), In: "body", Rule: "required"}},
		},
		"the listed fields are valid": {
			body:         `{"name":"Ada","email":"nope"}`,
			validateOnly: []string{"name"},
		},
		"a wildcard in dot syntax": {
			body:         `{"name":"Ada","items":[{"qty":1},{"qty":1},{"qty":1},{"qty":0}]}`,
			validateOnly: []string{"items.*.qty"},
			want: []httpvalidation.FieldError{
				{Path: path("items", 3, "qty"), In: "body", Rule: "gte", Param: "1"},
			},
		},
		"a wildcard in bracket syntax": {
			body:         `{"name":"Ada","items":[{"qty":1},{"qty":1},{"qty":1},{"qty":0}]}`,
			validateOnly: []string{"items[*].qty"},
			want: []httpvalidation.FieldError{
				{Path: path("items", 3, "qty"), In: "body", Rule: "gte", Param: "1"},
			},
		},
		"an index": {
			body:         `{"name":"Ada","items":[{"qty":0},{"qty":0}]}`,
			validateOnly: []string{"items[1].qty"},
			want: []httpvalidation.FieldError{
				{Path: path("items", 1, "qty"), In: "body", Rule: "gte", Param: "1"},
			},
		},
		"a map key holding dots": {
			body:         `{"name":"Ada","labels":{"app.kubernetes.io/name":"far too long","env":"far too long"}}`,
			validateOnly: []string{"labels[app.kubernetes.io/name]"},
			want: []httpvalidation.FieldError{
				{Path: path("labels", "app.kubernetes.io/name"), In: "body", Rule: "max", Param: "8"},
			},
		},
		"an integer map key": {
			body:         `{"name":"Ada","slots":{"3":"far too long","4":"far too long"}}`,
			validateOnly: []string{"slots.3"},
			want:         []httpvalidation.FieldError{{Path: path("slots", "3"), In: "body", Rule: "max", Param: "8"}},
		},
		"a shorter pattern": {
			body:         `{"name":"Ada","items":[{"qty":0}]}`,
			validateOnly: []string{"items"},
		},
		"an entry without a path": {
			body:         `{"total":-1}`,
			validateOnly: []string{"name"},
			want:         []httpvalidation.FieldError{{Path: path("name"), In: "body", Rule: "required"}},
		},
		"no header, an entry without a path": {
			body: `{"total":-1}`,
			want: []httpvalidation.FieldError{
				{In: "body", Rule: "total_positive"},
				{Path: path("name"), In: "body", Rule: "required"},
			},
		},
		"nothing listed": {
			body:         `{"email":"nope"}`,
			validateOnly: []string{""},
		},
		"an empty entry": {
			body:         `{"email":"nope","items":[{"qty":0}]}`,
			validateOnly: []string{"name,, email"},
			want: []httpvalidation.FieldError{
				{Path: path("email"), In: "body", Rule: "email"},
				{Path: path("name"), In: "body", Rule: "required"},
			},
		},
		"two headers": {
			body:         `{"email":"nope","items":[{"qty":0}]}`,
			validateOnly: []string{"name", "email"},
			want: []httpvalidation.FieldError{
				{Path: path("email"), In: "body", Rule: "email"},
				{Path: path("name"), In: "body", Rule: "required"},
			},
		},
		"no header": {
			body: `{"email":"nope"}`,
			want: []httpvalidation.FieldError{
				{Path: path("email"), In: "body", Rule: "email"},
				{Path: path("name"), In: "body", Rule: "required"},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var handled calls

			e := newRouter(t, structs(t, &lookups{}, wholeOrder()), orders(create(&handled), nil))

			w := post(t, e, tc.body, precognitive(tc.validateOnly...))

			assert.Zero(t, handled.count(), "the handler doesn't run")
			assert.Equal(t, "true", w.Header().Get("Precognition"))

			if tc.want == nil {
				assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
				assert.Equal(t, "true", w.Header().Get("Precognition-Success"))

				return
			}

			require.Equal(t, http.StatusUnprocessableEntity, w.Code)
			assert.Equal(t, tc.want, decodeProblem(t, w).Errors)
			assert.Empty(t, w.Header().Get("Precognition-Success"))
		})
	}
}

func TestValidateOnlyMalformedPattern(t *testing.T) {
	for _, pattern := range []string{"items[0.qty", "items..qty", "items]0"} {
		t.Run(pattern, func(t *testing.T) {
			l := &lookups{}
			e := newRouter(t, structs(t, l), orders(create(&calls{}), nil))

			w := post(t, e, `{"sku":"SKU-1"}`, precognitive("name, "+pattern))

			require.Equal(t, http.StatusBadRequest, w.Code)
			assert.Equal(t, "true", w.Header().Get("Precognition"))

			p := decodeProblem(t, w)

			assert.Equal(t, "invalid_validate_only", p.Code)
			assert.Contains(t, p.Detail, `"`+pattern+`"`)

			precognitive, _ := l.seen()

			assert.Empty(t, precognitive, "nothing is validated")
		})
	}
}

func TestValidateOnlyMalformedPatternMatchesSentinel(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/orders", strings.NewReader(`{}`))
	r.Header = precognitive("items[0.qty")
	r.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)

	err := precognition.For[createOrder]()(func(*echo.Context) error { return nil })(
		echo.New().NewContext(r, httptest.NewRecorder()),
	)

	require.ErrorIs(t, err, precognition.ErrInvalidValidateOnly)
	assert.Contains(t, err.Error(), `"items[0.qty"`)
}

func TestValidateOnlyKeepsAValidatorFault(t *testing.T) {
	e := newRouter(t, []httpvalidation.Validator{faulty{}}, orders(create(&calls{}), nil))

	w := post(t, e, `{"name":"Ada"}`, precognitive("name"))

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "true", w.Header().Get("Precognition"))
	assert.Empty(t, w.Header().Get("Precognition-Success"))
}
