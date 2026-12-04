package httprouter_test

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/sikhlana/pkg/http/httprouter"
	"github.com/sikhlana/pkg/http/httpserver"
	"github.com/sikhlana/pkg/http/httpvalidation"
	"github.com/sikhlana/pkg/kernelrun"
)

// createItem is a bind target with a required name and an optional SKU checked by the sku rule.
type createItem struct {
	Name string `json:"name" validate:"required"`
	SKU  string `json:"sku"  validate:"omitempty,sku"`
}

// named is a bind target with a required name and no custom rule.
type named struct {
	Name string `json:"name" validate:"required"`
}

// stamped is a bind target whose store is checked by the tenant rule.
type stamped struct {
	Store string `json:"store" validate:"tenant"`
}

// validation is the JSON a validation problem is written as.
type validation struct {
	Code   string                      `json:"code"`
	Errors []httpvalidation.FieldError `json:"errors"`
}

// tenantKey is the request context key the tenant middleware sets.
type tenantKey struct{}

// skuRule is a field rule for tag sku, passing values starting with SKU-.
func skuRule() httpvalidation.Rule {
	return httpvalidation.FieldRule("sku", func(_ context.Context, fl validator.FieldLevel) bool {
		return strings.HasPrefix(fl.Field().String(), "SKU-")
	})
}

// tenantRule is a field rule for tag tenant, passing only when the context carries the tenant acme.
func tenantRule() httpvalidation.Rule {
	return httpvalidation.FieldRule("tenant", func(ctx context.Context, _ validator.FieldLevel) bool {
		return ctx.Value(tenantKey{}) == "acme"
	})
}

// validating is a Handler serving POST path that binds into a T, validates it with validate and answers 204.
func validating[T any](path string, validate func(*echo.Context, any) error) route {
	return route{method: http.MethodPost, path: path, h: func(c *echo.Context) error {
		var target T

		if err := c.Bind(&target); err != nil {
			return err
		}

		if err := validate(c, &target); err != nil {
			return err
		}

		return c.NoContent(http.StatusNoContent)
	}}
}

// validate calls c.Validate.
func validate(c *echo.Context, v any) error {
	return c.Validate(v)
}

// validateCtx calls c.ValidateCtx.
func validateCtx(c *echo.Context, v any) error {
	return c.ValidateCtx(v)
}

// tenant returns middleware putting the tenant acme on the request's context.
func tenant() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			r := c.Request()
			c.SetRequest(r.WithContext(context.WithValue(r.Context(), tenantKey{}, "acme")))

			return next(c)
		}
	}
}

// validated builds a router without fx, taking rules and validators.
func validated(
	t *testing.T,
	rules []httpvalidation.Rule,
	validators []httpvalidation.Validator,
	handlers ...httprouter.Handler,
) *echo.Echo {
	t.Helper()

	e, err := httprouter.NewProvider(httprouter.ProviderParams{
		Logger:     slog.New(slog.DiscardHandler),
		Rules:      rules,
		Validators: validators,
	})(plain(), handlers)
	require.NoError(t, err)

	return e
}

// requireValidation requires body to be a validation problem and returns its entries.
func requireValidation(t *testing.T, body []byte) []httpvalidation.FieldError {
	t.Helper()

	v := decodeJSON[validation](t, body)

	require.Equal(t, "validation_failed", v.Code)

	return v.Errors
}

func TestValidateThroughEveryServer(t *testing.T) {
	var api, admin response

	probe := kernelrun.ProvideRunner("probe", func(s servers) kernelrun.Func {
		return func(ctx context.Context) error {
			header := http.Header{echo.HeaderContentType: {"application/json"}}

			var err error

			if api, err = fetch(ctx, s.API, http.MethodPost, "/items", `{"sku":"abc"}`, header); err != nil {
				return err
			}

			admin, err = fetch(ctx, s.Admin, http.MethodPost, "/items", `{"sku":"abc"}`, header)

			return err
		}
	})

	items := func() route { return validating[createItem]("/items", validate) }

	require.NoError(t, kernelrun.Run(t.Context(), kernelrun.Options{StopTimeout: 5 * time.Second},
		modules(),
		httpvalidation.ProvideRule(skuRule),
		httprouter.ProvideServer("api", plain, items),
		httprouter.ProvideServer("admin", plain, items),
		httpserver.ProvideRunner("api"),
		httpserver.ProvideRunner("admin"),
		probe,
	))

	for server, resp := range map[string]response{"api": api, "admin": admin} {
		require.Equal(t, http.StatusUnprocessableEntity, resp.Status, server)
		assert.Equal(t, echo.MIMEApplicationProblemJSON, resp.Header.Get(echo.HeaderContentType), server)
		assert.Equal(t, []httpvalidation.FieldError{
			{Field: "name", In: "body", Rule: "required"},
			{Field: "sku", In: "body", Rule: "sku"},
		}, requireValidation(t, []byte(resp.Body)), server)
	}
}

func TestValidateDuplicateRuleFailsStartup(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger,
		modules(),
		httpvalidation.ProvideRule(skuRule),
		httpvalidation.ProvideRule(skuRule),
		httprouter.ProvideServer("api", plain),
		fx.Invoke(func(servers) {}),
	)

	require.ErrorIs(t, app.Err(), httpvalidation.ErrDuplicateRule)
	assert.Contains(t, app.Err().Error(), `building router "api": building validator: `)
	assert.Contains(t, app.Err().Error(), `"sku"`)
}

func TestValidateBindingAlone(t *testing.T) {
	t.Parallel()

	e := router(t, plain(), binding[createItem](http.MethodPost, "/items"))

	w := send(t, e, http.MethodPost, "/items", "application/json", "", `{"sku":"abc"}`)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, createItem{SKU: "abc"}, decodeJSON[createItem](t, w.Body.Bytes()))
}

func TestValidateCtxSeesTheRequestsContext(t *testing.T) {
	t.Parallel()

	withCtx := validating[stamped]("/ctx", validateCtx)
	withCtx.mws = []echo.MiddlewareFunc{tenant()}

	withoutCtx := validating[stamped]("/plain", validate)
	withoutCtx.mws = []echo.MiddlewareFunc{tenant()}

	e := validated(t, []httpvalidation.Rule{tenantRule()}, nil, withCtx, withoutCtx)

	w := send(t, e, http.MethodPost, "/ctx", "application/json", "", `{"store":"a"}`)

	assert.Equal(t, http.StatusNoContent, w.Code)

	w = send(t, e, http.MethodPost, "/plain", "application/json", "", `{"store":"a"}`)

	requireProblem(t, w, http.StatusUnprocessableEntity)
	assert.Equal(t,
		[]httpvalidation.FieldError{{Field: "store", In: "body", Rule: "tenant"}},
		requireValidation(t, w.Body.Bytes()),
	)
}

func TestStandaloneRouterTakesRules(t *testing.T) {
	t.Parallel()

	e := validated(t, []httpvalidation.Rule{skuRule()}, nil, validating[createItem]("/items", validate))

	w := send(t, e, http.MethodPost, "/items", "application/json", "", `{"name":"a","sku":"abc"}`)

	requireProblem(t, w, http.StatusUnprocessableEntity)
	assert.Equal(t,
		[]httpvalidation.FieldError{{Field: "sku", In: "body", Rule: "sku"}},
		requireValidation(t, w.Body.Bytes()),
	)
}

func TestStandaloneRouterTakesValidators(t *testing.T) {
	t.Parallel()

	limits := validatorFunc(func(context.Context, any) error {
		return &httpvalidation.Error{Fields: []httpvalidation.FieldError{{In: "body", Rule: "limits"}}}
	})

	e := validated(t, nil, []httpvalidation.Validator{nil, limits}, validating[named]("/items", validate))

	w := send(t, e, http.MethodPost, "/items", "application/json", "", `{"name":"a"}`)

	requireProblem(t, w, http.StatusUnprocessableEntity)
	assert.Equal(t,
		[]httpvalidation.FieldError{{In: "body", Rule: "limits"}},
		requireValidation(t, w.Body.Bytes()),
	)
}

func TestStandaloneRouterWithoutRulesOrValidators(t *testing.T) {
	t.Parallel()

	e := validated(t, nil, nil, validating[named]("/items", validate))

	w := send(t, e, http.MethodPost, "/items", "application/json", "", `{}`)

	requireProblem(t, w, http.StatusUnprocessableEntity)
	assert.Equal(t,
		[]httpvalidation.FieldError{{Field: "name", In: "body", Rule: "required"}},
		requireValidation(t, w.Body.Bytes()),
	)

	w = send(t, e, http.MethodPost, "/items", "application/json", "", `{"name":"a"}`)

	assert.Equal(t, http.StatusNoContent, w.Code)
}

func TestStandaloneRouterRuleFailures(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		rules []httpvalidation.Rule
		err   error
	}{
		"duplicate": {[]httpvalidation.Rule{skuRule(), skuRule()}, httpvalidation.ErrDuplicateRule},
		"invalid":   {[]httpvalidation.Rule{httpvalidation.FieldRule("required", nil)}, httpvalidation.ErrInvalidRule},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := httprouter.NewProvider(httprouter.ProviderParams{
				Logger: slog.New(slog.DiscardHandler),
				Rules:  tc.rules,
			})(plain(), nil)

			require.ErrorIs(t, err, tc.err)
			assert.Contains(t, err.Error(), "building validator: ")
		})
	}
}

// validatorFunc is an httpvalidation.Validator calling its function.
type validatorFunc func(ctx context.Context, v any) error

func (f validatorFunc) Validate(ctx context.Context, v any) error {
	return f(ctx, v)
}
