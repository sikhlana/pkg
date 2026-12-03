package httpproblem

import (
	"errors"
	"maps"
	"net/http"
	"strings"
)

// aboutBlank is the type of a problem whose error provides none.
const aboutBlank = "about:blank"

// From builds the problem answering r for err. Each member comes from the error in err's chain implementing its
// interface, the outermost match winning (the first found unwrapping from err itself). Without one, the status is
// 500, as it is when the outermost StatusCoder returns 0; the title is the status's text, the type about:blank, the
// code the status's text in snake_case (none for a status without text), and the instance r's escaped path. The
// detail comes only from a Detailer: err's message never appears in the problem. Extensions are a copy of the
// Extender's members, so changing them leaves the error's untouched.
func From(r *http.Request, err error) Details {
	d := Details{
		Status:   http.StatusInternalServerError,
		Type:     aboutBlank,
		Instance: r.URL.EscapedPath(),
	}

	if e, ok := errors.AsType[StatusCoder](err); ok && e.StatusCode() != 0 {
		d.Status = e.StatusCode()
	}

	d.Title = http.StatusText(d.Status)
	d.Code = snakeCase(d.Title)

	if e, ok := errors.AsType[Titler](err); ok {
		d.Title = e.Title()
	}

	if e, ok := errors.AsType[Detailer](err); ok {
		d.Detail = e.Detail()
	}

	if e, ok := errors.AsType[Typer](err); ok {
		d.Type = e.Type()
	}

	if e, ok := errors.AsType[Coder](err); ok {
		d.Code = e.Code()
	}

	if e, ok := errors.AsType[Instancer](err); ok {
		d.Instance = e.Instance()
	}

	if e, ok := errors.AsType[Extender](err); ok {
		d.Extensions = maps.Clone(e.Extensions())
	}

	return d
}

// snakeCase returns a status's text in lowercase with spaces as underscores.
func snakeCase(text string) string {
	return strings.ToLower(strings.ReplaceAll(text, " ", "_"))
}
