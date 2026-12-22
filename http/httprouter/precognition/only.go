package precognition

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// headerValidateOnly is the request header listing the fields a precognitive request asks about.
const headerValidateOnly = "Precognition-Validate-Only"

// wildcard is the pattern segment matching any one segment.
const wildcard = "*"

// only holds the patterns a Precognition-Validate-Only header lists. A nil *only filters nothing.
type only struct {
	patterns []httpvalidation.Path
}

// readOnly reads h's Precognition-Validate-Only header: nil when it's absent, and otherwise its comma-separated
// patterns, each trimmed and parsed by [httpvalidation.ParsePath], an empty one ignored, so a header with none filters
// every entry out. A pattern that isn't a path fails with an error matching [ErrInvalidValidateOnly].
func readOnly(h http.Header) (*only, error) {
	// Header.Get can't tell an absent header from an empty one, which filters everything out.
	values := h.Values(headerValidateOnly)

	if values == nil {
		return nil, nil //nolint:nilnil // An absent header filters nothing, which a nil *only stands for.
	}

	o := &only{}

	for _, value := range values {
		for pattern := range strings.SplitSeq(value, ",") {
			pattern = strings.TrimSpace(pattern)

			if pattern == "" {
				continue
			}

			p, err := httpvalidation.ParsePath(pattern)
			if err != nil {
				return nil, &validateOnlyError{pattern: pattern}
			}

			o.patterns = append(o.patterns, p)
		}
	}

	return o, nil
}

// filter returns err with only the entries a pattern matches when it's an [*httpvalidation.Error], and nil when none
// is left. Any other error, a validator's own fault, is returned as it is, as is every error when o is nil.
func (o *only) filter(err error) error {
	verr, ok := errors.AsType[*httpvalidation.Error](err)

	if o == nil || !ok {
		return err
	}

	var kept []httpvalidation.FieldError

	for _, f := range verr.Fields {
		if o.matches(f.Path) {
			kept = append(kept, f)
		}
	}

	if len(kept) == 0 {
		return nil
	}

	return &httpvalidation.Error{Fields: kept}
}

// matches reports whether a pattern matches path: one of the same length whose every segment is the wildcard or has
// the same text, an index's decimal or a name, whatever the kinds. An empty path matches nothing.
func (o *only) matches(path httpvalidation.Path) bool {
	return slices.ContainsFunc(o.patterns, func(pattern httpvalidation.Path) bool {
		return slices.EqualFunc(pattern, path, func(p, s httpvalidation.Segment) bool {
			return p.String() == wildcard || p.String() == s.String()
		})
	})
}
