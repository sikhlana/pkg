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

	// ErrUnsupportedFormat is returned when the config file's extension names no format viper knows, such as .xyz, or
	// one it knows but has no decoder for, such as .ini.
	ErrUnsupportedFormat = errors.New("unsupported config format")

	// ErrUndecodableValue is returned when a value doesn't decode as its field's type: a number, a bool, a duration, a
	// type that decodes itself from text, or a value of another type altogether. The error names the key and the
	// expected type, never the value.
	ErrUndecodableValue = errors.New("undecodable config value")

	// ErrUnexportedEmbedded is returned when the config type squashes an embedded pointer to an unexported struct,
	// which decoding can't allocate.
	ErrUnexportedEmbedded = errors.New("unexported embedded pointer")

	// ErrInvalidEntryName is returned when a default map entry's name is empty or holds a dot, which no key could
	// reach.
	ErrInvalidEntryName = errors.New("invalid entry name")

	// ErrUnknownKeys is returned when the config file sets keys that match no field and Options.AllowUnknownKeys
	// isn't set. The error lists every such key in full, sorted, except below a type that contains itself, where
	// decoding finds them and names them under their section.
	ErrUnknownKeys = errors.New("unknown config keys")
)
