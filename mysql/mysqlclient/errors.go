package mysqlclient

import "errors"

// ErrInvalidName fails startup for a ProvideClient given an empty name, or one with a character other than a letter, a
// digit, "-", "_" or ".". The error carries the name.
var ErrInvalidName = errors.New("invalid client name")
