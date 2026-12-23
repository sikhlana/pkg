package precognition_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httprouter/precognition"
	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// vary returns the values w's Vary headers list, split at commas.
func vary(w *httptest.ResponseRecorder) []string {
	var values []string

	for _, v := range w.Header().Values(echo.HeaderVary) {
		for value := range strings.SplitSeq(v, ",") {
			values = append(values, strings.TrimSpace(value))
		}
	}

	return values
}

func TestForValidRequest(t *testing.T) {
	var handled calls

	e := newRouter(t, structs(t, &lookups{}), orders(create(&handled), nil))

	w := post(t, e, `{"name":"Ada"}`, precognitive())

	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Empty(t, w.Body.String())
	assert.Equal(t, "true", w.Header().Get("Precognition-Success"))
	assert.Zero(t, handled.count(), "the handler doesn't run")
}

func TestForInvalidRequest(t *testing.T) {
	var handled calls

	e := newRouter(t, structs(t, &lookups{}), orders(create(&handled), nil))

	w := post(t, e, `{"email":"ada@example.com"}`, precognitive())

	require.Equal(t, http.StatusUnprocessableEntity, w.Code)

	p := decodeProblem(t, w)

	assert.Equal(t, "validation_failed", p.Code)
	assert.Equal(t, []httpvalidation.FieldError{{Path: path("name"), In: "body", Rule: "required"}}, p.Errors)
	assert.Empty(t, w.Header().Get("Precognition-Success"))
	assert.Zero(t, handled.count(), "the handler doesn't run")
}

func TestForUnbindableBody(t *testing.T) {
	var handled calls

	e := newRouter(t, structs(t, &lookups{}), orders(create(&handled), nil))

	w := post(t, e, `{"name":`, precognitive())

	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "malformed_body", decodeProblem(t, w).Code)
	assert.Zero(t, handled.count(), "the handler doesn't run")
}

func TestForEarlierMiddlewareRuns(t *testing.T) {
	var handled calls

	l := &lookups{}
	refuse := func(echo.HandlerFunc) echo.HandlerFunc {
		return func(*echo.Context) error { return echo.ErrUnauthorized }
	}

	e := newRouter(t, structs(t, l), orders(create(&handled), []echo.MiddlewareFunc{refuse}))

	w := post(t, e, `{"name":"Ada","sku":"SKU-1"}`, precognitive())

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Empty(t, w.Header().Get("Precognition"), "For didn't answer")

	precognitive, ran := l.seen()

	assert.Empty(t, precognitive, "nothing is validated")
	assert.Zero(t, ran)
	assert.Zero(t, handled.count())
}

func TestForRouteMiddlewareAfterIt(t *testing.T) {
	var handled, after calls

	e := newRouter(t, structs(t, &lookups{}), orders(create(&handled), nil, recording(&after)))

	require.Equal(t, http.StatusNoContent, post(t, e, `{"name":"Ada"}`, precognitive()).Code)
	assert.Zero(t, after.count(), "middleware after For doesn't run on a precognitive request")

	require.Equal(t, http.StatusCreated, post(t, e, `{"name":"Ada"}`, nil).Code)
	assert.Equal(t, 1, after.count(), "it runs on a normal request")
	assert.Equal(t, 1, handled.count())
}

func TestForOtherRequests(t *testing.T) {
	for name, header := range map[string]http.Header{
		"no header":          nil,
		"Precognition false": {"Precognition": {"false"}},
		"Precognition TRUE":  {"Precognition": {"TRUE"}},
	} {
		t.Run(name, func(t *testing.T) {
			var handled calls

			e := newRouter(t, structs(t, &lookups{}), orders(create(&handled), nil))

			w := post(t, e, `{"name":"Ada","items":[{"qty":2}]}`, header)

			assert.Equal(t, http.StatusCreated, w.Code)
			assert.Equal(t, "Ada", w.Body.String(), "the handler binds the whole body")
			assert.Equal(t, 1, handled.count())
			assert.Empty(t, w.Header().Get("Precognition"))
		})
	}
}

func TestForPointerType(t *testing.T) {
	_, err := build(structs(t, &lookups{}), httprouter.RegisterFunc(func(g *echo.Group) {
		g.POST("/orders", create(&calls{}), precognition.For[*createOrder]())
	}))

	require.ErrorIs(t, err, httprouter.ErrRouteRegistration)
	assert.Contains(t, err.Error(), "*precognition_test.createOrder")
}

func TestForHeaders(t *testing.T) {
	e := newRouter(t, structs(t, &lookups{}), orders(create(&calls{}), nil))

	for name, tc := range map[string]struct {
		body   string
		status int
	}{
		"valid":      {body: `{"name":"Ada"}`, status: http.StatusNoContent},
		"invalid":    {body: `{}`, status: http.StatusUnprocessableEntity},
		"unbindable": {body: `{"name":`, status: http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			w := post(t, e, tc.body, precognitive())

			assert.Equal(t, tc.status, w.Code)
			assert.Equal(t, "true", w.Header().Get("Precognition"))
			assert.Equal(t, []string{"Precognition"}, vary(w))
		})
	}

	t.Run("normal request, handler's own failure", func(t *testing.T) {
		w := post(t, e, `{}`, nil)

		assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
		assert.Empty(t, w.Header().Get("Precognition"))
		assert.Equal(t, []string{"Precognition"}, vary(w))
	})
}

func TestForVaryBesideHandlers(t *testing.T) {
	e := newRouter(t, nil, httprouter.RegisterFunc(func(g *echo.Group) {
		g.POST("/orders", func(c *echo.Context) error {
			c.Response().Header().Set(echo.HeaderVary, echo.HeaderAccept)

			return c.String(http.StatusOK, "ok")
		}, precognition.For[createOrder]())
	}))

	w := post(t, e, `{"name":"Ada"}`, nil)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.ElementsMatch(t, []string{"Accept", "Precognition"}, vary(w))
	assert.Empty(t, w.Header().Get("Precognition"))
}
