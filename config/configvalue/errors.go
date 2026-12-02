package configvalue

import "errors"

var (
	// ErrInvalidFileURI reports text with the file scheme that breaks RFC 8089's rules as this package applies them: a
	// host other than localhost, user info, a relative path, a query or a fragment. The error never contains the text.
	ErrInvalidFileURI = errors.New("invalid file URI")

	// ErrInvalidValue reports a literal, or a file's contents, that doesn't decode as the value's type. The error names
	// the type, never the text.
	ErrInvalidValue = errors.New("value doesn't decode")

	// ErrUnsupportedType reports a value whose type is none of string, []byte, int, float64 and a type that decodes
	// itself from text, or a literal source to Open that can't give its bytes. The error names the type.
	ErrUnsupportedType = errors.New("unsupported value type")

	// ErrUnset reports opening a value that nothing set.
	ErrUnset = errors.New("value not set")

	// ErrFileTooLarge reports a file larger than 1 MiB. The error names the path.
	ErrFileTooLarge = errors.New("file larger than 1 MiB")

	// ErrNegativeInterval reports opening with a negative Options.Interval.
	ErrNegativeInterval = errors.New("reload interval must not be negative")
)
