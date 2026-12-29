package httprouter

import (
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
)

// returnForm returns the router's outermost middleware, which puts the multipart form parsed further in back on the
// request the router was handed. net/http removes a form's temp files only through the request it handed out, and
// everything past the context timeout, or any middleware that adds to the context, works on a copy.
func returnForm() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			req := c.Request()

			defer func() {
				if form := c.Request().MultipartForm; form != nil {
					req.MultipartForm = form
				}
			}()

			return next(c)
		}
	}
}

// limitedCSRF is Echo's CSRF middleware for use inside the body limit. Reading a token from a form parses the whole
// body, and Echo drops the error of a body over the limit: it would answer with a missing token, or, with the token
// found elsewhere, run the handler with an empty form. limitedCSRF fails such a request with the limit's 413.
type limitedCSRF struct {
	middleware.CSRFConfig
}

// ToMiddleware builds the middleware, as Echo's config does.
func (l limitedCSRF) ToMiddleware() (echo.MiddlewareFunc, error) {
	l.ErrorHandler = func(c *echo.Context, err error) error {
		if limitErr := overLimit(c); limitErr != nil {
			return limitErr
		}

		return err
	}

	csrf, err := l.CSRFConfig.ToMiddleware()
	if err != nil {
		return nil, err
	}

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return csrf(func(c *echo.Context) error {
			if limitErr := overLimit(c); limitErr != nil {
				return limitErr
			}

			return next(c)
		})
	}, nil
}

// overLimit returns the body limit's error when c's body has already been read past it. The limit repeats that error
// on every later read, even an empty one, which reads nothing more.
func overLimit(c *echo.Context) error {
	_, err := c.Request().Body.Read(nil)

	return err
}
