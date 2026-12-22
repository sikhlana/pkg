// Package precognition answers precognitive requests on httprouter routes, the protocol of Laravel's Precognition: a
// form asks the server to validate what the user has entered so far, without running the action. Route middleware
// built by [For] names the type the route's handler binds into. A request sending Precognition: true is bound into a
// new value of that type and validated through the router's own binder and validators, then answered without running
// the handler: a 204 with Precognition-Success: true when it's valid, and the error otherwise, http/httpvalidation's
// 422 problem for a validation failure. Precognition-Validate-Only limits the answer to the fields it lists. Any other
// request reaches the handler with its body unread. [IsPrecognitive] lets a rule skip costly work during a precognitive
// validation, and [Requested] lets middleware before the route's, such as a rate limiter's key function, tell a
// precognitive request apart. The package has no Module, Config or wiring: it binds and validates through the router's
// [echo.Context.Bind] and [echo.Context.ValidateCtx], which already use the app's codecs and validators.
package precognition

import (
	"fmt"
	"net/http"
	"reflect"

	"github.com/labstack/echo/v5"
)

// headerPrecognitionSuccess is the header a precognitive answer carries when the request is valid.
const headerPrecognitionSuccess = "Precognition-Success"

// For returns route middleware answering precognitive requests for a route whose handler binds into a T. List it last
// among the route's middleware: it never calls the rest of the chain for a precognitive request, so route middleware
// listed after it, such as a limiter or an authorisation check, doesn't run on one.
//
// A request whose Precognition header is exactly true is answered with Precognition: true. Its
// Precognition-Validate-Only patterns are read first, and one that isn't a path fails with an error matching
// [ErrInvalidValidateOnly], a 400, before anything is bound. Its body is then bound into a new T with
// [echo.Context.Bind], and validated with [echo.Context.ValidateCtx], whose context [IsPrecognitive] reports as
// precognitive. A binding error is returned as it is, as is a validator's own fault; an [*httpvalidation.Error] is
// returned with only the entries the patterns match. A valid request, or one whose failure the patterns filter out
// entirely, gets a 204 with Precognition-Success: true. Every other request goes to the rest of the chain with its body
// unread. Every response passing through lists Precognition in its Vary header, appended when its status is written,
// so a handler setting Vary keeps it.
//
// T is the type the handler binds into, not a pointer to it: CreateOrder, or a proto message type. For panics for a
// pointer type, naming it; called while a handler registers its routes, that fails the router's build.
func For[T any]() echo.MiddlewareFunc {
	if t := reflect.TypeFor[T](); t.Kind() == reflect.Pointer {
		panic(fmt.Sprintf("precognition: For: %v is a pointer type; give For the type the handler binds into", t))
	}

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if !Requested(c.Request()) {
				varyOnPrecognition(c)

				return next(c)
			}

			h := c.Response().Header()
			h.Add(echo.HeaderVary, headerPrecognition)
			h.Set(headerPrecognition, "true")

			return answer[T](c)
		}
	}
}

// answer binds a precognitive request into a new T and validates it, as [For] describes.
func answer[T any](c *echo.Context) error {
	o, err := readOnly(c.Request().Header)
	if err != nil {
		return err
	}

	v := new(T)

	if err = c.Bind(v); err != nil {
		return err
	}

	r := c.Request()
	c.SetRequest(r.WithContext(withPrecognitive(r.Context())))

	if err = o.filter(c.ValidateCtx(v)); err != nil {
		return err
	}

	c.Response().Header().Set(headerPrecognitionSuccess, "true")

	return c.NoContent(http.StatusNoContent)
}

// varyOnPrecognition lists Precognition in the Vary header of c's response when its status is written, so a handler
// that sets Vary with Header().Set keeps it, or right away when the response doesn't unwrap to an [echo.Response].
func varyOnPrecognition(c *echo.Context) {
	resp, err := echo.UnwrapResponse(c.Response())
	if err != nil {
		c.Response().Header().Add(echo.HeaderVary, headerPrecognition)

		return
	}

	resp.Before(func() {
		resp.Header().Add(echo.HeaderVary, headerPrecognition)
	})
}
