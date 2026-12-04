package httprestclient

import "errors"

var (
	// ErrNilClient fails a Provider build given a nil *http.Client, rather than let resty build a transport of its own.
	ErrNilClient = errors.New("nil http client")

	// ErrInvalidName fails startup for a ProvideClient given an empty name, or one with a character other than a
	// letter, a digit, "-", "_" or ".". The error carries the name.
	ErrInvalidName = errors.New("invalid client name")
)
