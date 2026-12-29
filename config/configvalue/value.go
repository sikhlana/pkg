package configvalue

import (
	"bytes"
	"encoding"
	"fmt"
	"log/slog"
	"net/url"
	"reflect"
	"strconv"
	"strings"
)

// redacted stands in for a literal wherever a value is printed.
const redacted = "[redacted]"

// Value is a config value given as a literal or as an RFC 8089 file URI, chosen by the operator in the text. T is a
// string, a []byte, an int, a float64, or a type whose pointer implements encoding.TextUnmarshaler. The zero Value is
// unset.
//
// A literal decodes when the config loads; a file-backed value reads nothing until it's opened. Formatting or logging
// a Value shows the path, or a redaction for a literal.
type Value[T any] struct {
	path string

	// literal is nil unless the value holds a literal. It's behind two pointers to keep it from fmt, which calls no
	// methods on a value in a struct's unexported field: it prints a nested pointer as its address, but follows it once
	// for a verb pointers don't take, such as %s.
	literal **literal[T]
}

// literal is a literal as a Value holds it.
type literal[T any] struct {
	value T

	// text is the original text when the literal was decoded from config, which Open gives the parser as its bytes.
	text []byte
}

// String is a Value holding a string, such as a password.
type String = Value[string]

// Bytes is a Value holding bytes as they are, such as a key.
type Bytes = Value[[]byte]

// Int is a Value holding an int, decoded as a base-10 integer.
type Int = Value[int]

// Float is a Value holding a float64.
type Float = Value[float64]

// Literal returns a Value holding v, for defaults and code that builds configs.
func Literal[T any](v T) Value[T] {
	return Value[T]{literal: new(&literal[T]{value: v})}
}

// IsSet reports whether the value holds a literal or a path.
func (v Value[T]) IsSet() bool {
	return v.path != "" || v.literal != nil
}

// Path returns the file backing the value, and false for a literal or an unset value.
func (v Value[T]) Path() (string, bool) {
	return v.path, v.path != ""
}

// String returns the backing path, a redaction for a literal, or nothing when unset.
func (v Value[T]) String() string {
	switch {
	case v.path != "":
		return v.path
	case v.literal != nil:
		return redacted
	default:
		return ""
	}
}

// GoString returns what String does, so %#v shows no literal either.
func (v Value[T]) GoString() string {
	return v.String()
}

// LogValue logs the value as String does, so a record never contains a literal.
func (v Value[T]) LogValue() slog.Value {
	return slog.StringValue(v.String())
}

// UnmarshalText sets the value from config text. Text whose scheme is file, compared case-insensitively, is a file URI
// that must have an empty or localhost host, an absolute path and no query or fragment, failing with
// ErrInvalidFileURI otherwise; its path is percent-decoded. Any other text is a literal, decoded by T, failing with
// ErrInvalidValue or ErrUnsupportedType. Empty text leaves the value unset. Errors never contain the text.
func (v *Value[T]) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		*v = Value[T]{}

		return nil
	}

	if isFileURI(text) {
		path, err := parseFileURI(string(text))
		if err != nil {
			return err
		}

		*v = Value[T]{path: path}

		return nil
	}

	l := &literal[T]{text: bytes.Clone(text)}

	if err := decode(&l.value, text); err != nil {
		return err
	}

	*v = Value[T]{literal: &l}

	return nil
}

// File is a config value read from a file, whose text is always a path, never a URI or a literal. It's for exceptional
// cases, such as a module that must keep an existing *_file key working; a new setting should be a Value, which takes a
// file: URI. T is as for Value. The zero File is unset.
type File[T any] struct {
	path string
}

// FromPath returns a File backed by path, for defaults and code that builds configs.
func FromPath[T any](path string) File[T] {
	return File[T]{path: path}
}

// IsSet reports whether the value holds a path.
func (f File[T]) IsSet() bool {
	return f.path != ""
}

// Path returns the file backing the value as it was given, relative or not, or nothing when unset.
func (f File[T]) Path() string {
	return f.path
}

// String returns the backing path.
func (f File[T]) String() string {
	return f.path
}

// LogValue logs the backing path.
func (f File[T]) LogValue() slog.Value {
	return slog.StringValue(f.path)
}

// UnmarshalText sets the path to text as it is. A relative path is resolved against the working directory when the
// value is opened. Empty text leaves the value unset.
func (f *File[T]) UnmarshalText(text []byte) error {
	f.path = string(text)

	return nil
}

// isFileURI reports whether text's scheme is file.
func isFileURI(text []byte) bool {
	const scheme = "file:"

	return len(text) >= len(scheme) && strings.EqualFold(string(text[:len(scheme)]), scheme)
}

// parseFileURI returns the path a file URI names.
func parseFileURI(text string) (string, error) {
	// A ? or # starts a query or a fragment wherever it appears, even one that's empty and leaves no trace in the
	// parsed URL.
	if strings.ContainsAny(text, "?#") {
		return "", fmt.Errorf("%w: a query or fragment", ErrInvalidFileURI)
	}

	u, err := url.Parse(text)
	if err != nil {
		// url.Error quotes the text.
		return "", fmt.Errorf("%w: malformed", ErrInvalidFileURI)
	}

	switch {
	case u.Opaque != "" || !strings.HasPrefix(u.Path, "/"):
		return "", fmt.Errorf("%w: a relative path", ErrInvalidFileURI)
	case u.User != nil:
		return "", fmt.Errorf("%w: user info", ErrInvalidFileURI)
	case u.Host != "" && !strings.EqualFold(u.Host, "localhost"):
		return "", fmt.Errorf("%w: a host other than localhost", ErrInvalidFileURI)
	}

	return u.Path, nil
}

// decode sets *dst from text by its type: a string as it is, a []byte as text's bytes, an int as a base-10 integer, a
// float64 as strconv parses one, and a type that decodes itself from text through UnmarshalText. Errors name the type,
// never the text.
func decode[T any](dst *T, text []byte) error {
	switch d := any(dst).(type) {
	case *string:
		*d = string(text)
	case *[]byte:
		*d = bytes.Clone(text)
	case *int:
		n, err := strconv.Atoi(string(text))
		if err != nil {
			return fmt.Errorf("%w as %s", ErrInvalidValue, typeName[T]())
		}

		*d = n
	case *float64:
		f, err := strconv.ParseFloat(string(text), 64)
		if err != nil {
			return fmt.Errorf("%w as %s", ErrInvalidValue, typeName[T]())
		}

		*d = f
	case encoding.TextUnmarshaler:
		if err := d.UnmarshalText(text); err != nil {
			return fmt.Errorf("%w as %s", ErrInvalidValue, typeName[T]())
		}
	default:
		return fmt.Errorf("%w: %s", ErrUnsupportedType, typeName[T]())
	}

	return nil
}

// typeName names T in errors.
func typeName[T any]() string {
	return reflect.TypeFor[T]().String()
}
