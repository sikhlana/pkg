package httprouter

import (
	"errors"
	"net/http"

	"github.com/labstack/echo/v5"

	"go.saifmahmud.name/pkg/http/httpproblem"
)

// aboutBlank is the type of a problem whose error provides none.
const aboutBlank = "about:blank"

// problemErrorer is an error that renders as the problem it returns, Echo's ProblemErrorer.
type problemErrorer interface {
	error
	ProblemError() *echo.ProblemError
}

// errorHandler returns the router's error handler: it renders err through w, as renderable adapts it, with the
// headers of the outermost [httpproblem.Headerer] in err's own chain, and renders nothing once the response is
// committed. The headers are taken from err, not from what renderable returns, since renderable may replace or unwrap
// past the error carrying them.
func errorHandler(w *httpproblem.Writer) echo.HTTPErrorHandler {
	return func(c *echo.Context, err error) {
		if resp, _ := echo.UnwrapResponse(c.Response()); resp != nil && resp.Committed {
			return
		}

		rendered := renderable(err)

		if h, ok := errors.AsType[httpproblem.Headerer](err); ok {
			rendered = &headeredError{error: rendered, header: h.Header()}
		}

		w.WriteError(c.Response(), c.Request(), rendered)
	}
}

// headeredError carries the headers of the error a handler returned over the error renderable made of it, which
// contributes every member.
type headeredError struct {
	error

	header http.Header
}

func (e *headeredError) Header() http.Header { return e.header }
func (e *headeredError) Unwrap() error       { return e.error }

// responseStatus returns the status the client gets for an error that renders with the status rendered, and whether
// the response is committed. Once it is, the client gets the status already sent, whatever the error renders with.
func responseStatus(c *echo.Context, rendered int) (int, bool) {
	resp, sent := echo.ResolveResponseStatus(c.Response(), nil)

	if resp != nil && resp.Committed {
		return sent, true
	}

	return rendered, false
}

// renderable returns the error httpproblem renders for err, resolving in the order Echo's
// ProblemDetailsHTTPErrorHandler does: an *echo.ProblemError in its chain renders with its members, then a
// ProblemErrorer's problem, a nil one as a 500. An *echo.HTTPError renders with its status, and its message as the
// detail when it has one, and the error it wraps contributes the rest. Any other error renders as it is.
func renderable(err error) error {
	if pe, ok := errors.AsType[*echo.ProblemError](err); ok {
		return newEchoProblemError(pe)
	}

	if pe, ok := errors.AsType[problemErrorer](err); ok {
		if p := pe.ProblemError(); p != nil {
			return newEchoProblemError(p)
		}

		return newEchoProblemError(&echo.ProblemError{})
	}

	if he, ok := errors.AsType[*echo.HTTPError](err); ok {
		if he.Message != "" {
			return detailedHTTPError{httpError{he}}
		}

		return httpError{he}
	}

	return err
}

// echoProblemError renders an *echo.ProblemError's members, with Echo's defaults for the empty ones, and leaves the
// instance to httpproblem when the problem has none.
type echoProblemError struct {
	problem echo.ProblemError
}

// newEchoProblemError returns an echoProblemError for a copy of p, with Echo's defaults applied: 500 for no status,
// about:blank for no type and the status's text for no title. The copy keeps p, which may be a shared sentinel,
// untouched.
func newEchoProblemError(p *echo.ProblemError) error {
	problem := *p

	if problem.Status == 0 {
		problem.Status = http.StatusInternalServerError
	}

	if problem.Type == "" {
		problem.Type = aboutBlank
	}

	if problem.Title == "" {
		problem.Title = http.StatusText(problem.Status)
	}

	if problem.Instance == "" {
		return echoProblemError{problem}
	}

	return instancedEchoProblemError{echoProblemError{problem}}
}

func (e echoProblemError) Error() string   { return e.problem.Error() }
func (e echoProblemError) StatusCode() int { return e.problem.Status }
func (e echoProblemError) Title() string   { return e.problem.Title }
func (e echoProblemError) Detail() string  { return e.problem.Detail }
func (e echoProblemError) Type() string    { return e.problem.Type }

// instancedEchoProblemError is an echoProblemError whose problem has an instance of its own.
type instancedEchoProblemError struct {
	echoProblemError
}

func (e instancedEchoProblemError) Instance() string { return e.problem.Instance }

// httpError renders an *echo.HTTPError's status and unwraps to the error it wraps, which contributes the problem's
// other members.
type httpError struct {
	err *echo.HTTPError
}

func (e httpError) Error() string   { return e.err.Error() }
func (e httpError) StatusCode() int { return e.err.Code }
func (e httpError) Unwrap() error   { return e.err.Unwrap() }

// detailedHTTPError is an httpError whose message is the problem's detail.
type detailedHTTPError struct {
	httpError
}

func (e detailedHTTPError) Detail() string { return e.err.Message }
