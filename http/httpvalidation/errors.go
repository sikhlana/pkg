package httpvalidation

import "errors"

var (
	// ErrDuplicateRule is two field rules for the same tag, or two struct rules for the same type, a pointer counting
	// as its element type. Carries the tag or type.
	ErrDuplicateRule = errors.New("duplicate rule")

	// ErrInvalidRule is a rule go-playground would refuse: an empty tag, a tag it reserves (required, omitempty,
	// dive and the like), a tag containing a character it reserves (such as "," or "|"), a struct rule without a
	// type, or a rule without a function. Carries the tag or type.
	ErrInvalidRule = errors.New("invalid rule")

	// ErrInvalidPath is path text [ParsePath] can't read, with an empty segment or an unclosed or stray bracket, or a
	// JSON path segment that is neither a string nor a non-negative integer fitting an int. Carries the text.
	ErrInvalidPath = errors.New("invalid path")
)
