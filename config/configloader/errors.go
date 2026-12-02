package configloader

import "errors"

var (
	// ErrInvalidName is returned when Options.Name is empty, starts with a digit, or holds anything other than ASCII
	// letters, digits, - and _.
	ErrInvalidName = errors.New("invalid name")

	// ErrMalformedFile is returned when the config file can't be parsed. The error names the file, its format and, where
	// the parser reports one, the position, but never the parser's message, which can quote the file's contents.
	ErrMalformedFile = errors.New("malformed config file")

	// ErrEnvNameCollision is returned when two keys would share an env name. The error names both keys and the name.
	ErrEnvNameCollision = errors.New("env name collision")

	// ErrUnknownKeys is returned when the config file sets keys that match no field and Options.AllowUnknownKeys
	// isn't set. The error lists every such key in full, sorted.
	ErrUnknownKeys = errors.New("unknown config keys")
)
