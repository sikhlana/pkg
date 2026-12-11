package httpproblem

import (
	"errors"
	"maps"
	"net/http"
	"slices"
)

// Writer writes errors as problems, adding the members of the extractors it's built with. The zero Writer has none.
// It's safe for concurrent use.
type Writer struct {
	extractors []Extractor
}

// NewWriter returns a Writer adding the given extractors' members to every problem, leaving out a nil extractor.
func NewWriter(extractors ...Extractor) *Writer {
	w := &Writer{}

	for _, e := range extractors {
		if e != nil {
			w.extractors = append(w.extractors, e)
		}
	}

	return w
}

// WriteError writes the problem [From] builds for err, answering r, with the [Extractor] members added and the
// error's own winning on a shared name. The problem is encoded before anything is written; when an extension member
// can't be encoded, it's written without its extension members. Content-Encoding, Content-Length and
// Content-Disposition are removed from rw's headers, since they described the body the problem replaces; other
// headers are kept, except those the outermost [Headerer] in err's chain carries, which replace them, Content-Type
// ([ContentType]) and those three aside. WriteError doesn't check whether rw is committed: a caller renders a problem
// only into a response it hasn't started.
func (w *Writer) WriteError(rw http.ResponseWriter, r *http.Request, err error) {
	d := From(r, err)

	if len(w.extractors) > 0 {
		extensions := map[string]any{}

		for _, e := range w.extractors {
			maps.Copy(extensions, e(r.Context()))
		}

		maps.Copy(extensions, d.Extensions)
		d.Extensions = extensions
	}

	body, encErr := d.MarshalJSON()
	if encErr != nil {
		d.Extensions = nil

		// Without extension members, a problem holds only strings and an int, which always encode.
		body, _ = d.MarshalJSON()
	}

	h := rw.Header()

	// Set before the writer's own headers, so an error naming one of those has it overwritten.
	if e, ok := errors.AsType[Headerer](err); ok {
		setHeaders(h, e.Header())
	}

	h.Del("Content-Encoding")
	h.Del("Content-Length")
	h.Del("Content-Disposition")
	h.Set("Content-Type", ContentType)

	rw.WriteHeader(d.Status)
	_, _ = rw.Write(body) //nolint:gosec // JSON written as application/problem+json, never rendered as HTML.
}

// setHeaders stores each of from's names in h under its [http.CanonicalHeaderKey], replacing h's values with a copy
// of from's, or removing the name when from has none for it.
func setHeaders(h, from http.Header) {
	for name, values := range from {
		key := http.CanonicalHeaderKey(name)

		if len(values) == 0 {
			h.Del(key)

			continue
		}

		h[key] = slices.Clone(values)
	}
}
