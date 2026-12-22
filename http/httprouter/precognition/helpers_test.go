package precognition_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httprouter/precognition"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// item is one line of an order.
type item struct {
	Qty int `json:"qty" validate:"gte=1"`
}

// createOrder is the body the test routes bind into. A negative total fails a rule on the order as a whole.
type createOrder struct {
	Name   string            `json:"name"   validate:"required"`
	Email  string            `json:"email"  validate:"omitempty,email"`
	SKU    string            `json:"sku"    validate:"omitempty,available"`
	Total  int               `json:"total"`
	Items  []item            `json:"items"  validate:"dive"`
	Labels map[string]string `json:"labels" validate:"dive,max=8"`
	Slots  map[int]string    `json:"slots"  validate:"dive,max=8"`
}

// lookups records the calls of the available rule: whether each one's context was precognitive, and how many ran the
// lookup the rule skips on a precognitive validation.
type lookups struct {
	mu           sync.Mutex
	precognitive []bool
	ran          int
}

// rule returns the available rule, recording its calls in l.
func (l *lookups) rule() httpvalidation.Rule {
	return httpvalidation.FieldRule("available", func(ctx context.Context, _ validator.FieldLevel) bool {
		l.mu.Lock()
		defer l.mu.Unlock()

		l.precognitive = append(l.precognitive, precognition.IsPrecognitive(ctx))

		if !precognition.IsPrecognitive(ctx) {
			l.ran++
		}

		return true
	})
}

// seen returns whether each call so far had a precognitive context, and how many ran the lookup.
func (l *lookups) seen() ([]bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]bool(nil), l.precognitive...), l.ran
}

// wholeOrder is a rule on createOrder as a whole, failing a negative total without naming a field.
func wholeOrder() httpvalidation.Rule {
	return httpvalidation.StructRule(createOrder{}, func(_ context.Context, sl validator.StructLevel) {
		if o, ok := reflect.TypeAssert[createOrder](sl.Current()); ok && o.Total < 0 {
			sl.ReportError(nil, "", "", "total_positive", "")
		}
	})
}

// calls counts the calls of a handler or middleware.
type calls struct {
	mu sync.Mutex
	n  int
}

// add counts a call.
func (c *calls) add() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.n++
}

// count returns the calls counted so far.
func (c *calls) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.n
}

// recording returns middleware counting its calls in c before calling the rest of the chain.
func recording(c *calls) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(ctx *echo.Context) error {
			c.add()

			return next(ctx)
		}
	}
}

// create returns a handler counting its calls in c, binding and validating a createOrder as a handler does, and
// answering 201 with the order's name.
func create(c *calls) echo.HandlerFunc {
	return func(ctx *echo.Context) error {
		c.add()

		var req createOrder

		if err := ctx.Bind(&req); err != nil {
			return err
		}

		if err := ctx.ValidateCtx(&req); err != nil {
			return err
		}

		return ctx.String(http.StatusCreated, req.Name)
	}
}

// orders returns a handler registering POST /orders with h, behind group middleware mws and route middleware
// routeMws, For first among them.
func orders(h echo.HandlerFunc, mws []echo.MiddlewareFunc, routeMws ...echo.MiddlewareFunc) httprouter.Handler {
	return httprouter.RegisterFunc(func(g *echo.Group) {
		g.Use(mws...)
		g.POST("/orders", h, append([]echo.MiddlewareFunc{precognition.For[createOrder]()}, routeMws...)...)
	})
}

// newRouter builds a router through httprouter's Provider with httpnegotiation's core codecs and validators, failing
// the test when the build fails.
func newRouter(t *testing.T, validators []httpvalidation.Validator, handlers ...httprouter.Handler) *echo.Echo {
	t.Helper()

	e, err := build(validators, handlers...)
	require.NoError(t, err)

	return e
}

// build builds a router through httprouter's Provider with httpnegotiation's core codecs and validators.
func build(validators []httpvalidation.Validator, handlers ...httprouter.Handler) (*echo.Echo, error) {
	return httprouter.NewProvider(httprouter.ProviderParams{
		Logger:     slog.New(slog.DiscardHandler),
		Codecs:     []httpnegotiation.Codec{httpnegotiation.JSON{}, httpnegotiation.Text{}},
		Validators: validators,
	})(httprouter.Spec{
		Config: httprouter.Config{Config: httpserver.Config{Host: "127.0.0.1", ShutdownTimeout: time.Second}},
	}, handlers)
}

// structs returns the struct validator running l's available rule, which createOrder's tags need, and extra, failing
// the test on an error.
func structs(t *testing.T, l *lookups, extra ...httpvalidation.Rule) []httpvalidation.Validator {
	t.Helper()

	v, err := httpvalidation.NewStructValidator(append([]httpvalidation.Rule{l.rule()}, extra...)...)
	require.NoError(t, err)

	return []httpvalidation.Validator{v}
}

// post sends a POST /orders with a JSON body and the given headers through e, and returns the response.
func post(t *testing.T, e *echo.Echo, body string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()

	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/orders", strings.NewReader(body))
	r.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)

	maps.Copy(r.Header, header)

	w := httptest.NewRecorder()

	e.ServeHTTP(w, r)

	return w
}

// precognitive returns the headers of a precognitive request, with the Precognition-Validate-Only values given.
func precognitive(validateOnly ...string) http.Header {
	h := http.Header{"Precognition": {"true"}}

	if validateOnly != nil {
		h["Precognition-Validate-Only"] = validateOnly
	}

	return h
}

// problem is the JSON a problem response carries.
type problem struct {
	Status int                         `json:"status"`
	Code   string                      `json:"code"`
	Detail string                      `json:"detail"`
	Errors []httpvalidation.FieldError `json:"errors"`
}

// decodeProblem decodes w's body as a problem, checking its media type.
func decodeProblem(t *testing.T, w *httptest.ResponseRecorder) problem {
	t.Helper()

	require.Equal(t, "application/problem+json", w.Header().Get(echo.HeaderContentType), w.Body.String())

	var p problem

	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &p))

	return p
}

// path builds an [httpvalidation.Path] from its segments: a string as a name and an int as an index.
func path(segments ...any) httpvalidation.Path {
	p := make(httpvalidation.Path, 0, len(segments))

	for _, s := range segments {
		switch s := s.(type) {
		case string:
			p = append(p, httpvalidation.NameSegment(s))
		case int:
			p = append(p, httpvalidation.IndexSegment(s))
		default:
			panic("path: a segment is neither a string nor an int")
		}
	}

	return p
}
