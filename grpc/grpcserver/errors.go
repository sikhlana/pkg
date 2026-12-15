package grpcserver

import "errors"

var (
	// ErrInvalidName fails startup for a [ProvideServer] or [ProvideInterceptor] given an empty name, or one with a
	// character other than a letter, a digit, "-", "_" or ".". The error carries the name.
	ErrInvalidName = errors.New("invalid server name")

	// ErrUnknownServer fails startup for a [ProvideInterceptor] naming no server [ProvideServer] provided. The error
	// carries the name.
	ErrUnknownServer = errors.New("unknown server")

	// ErrServiceRegistration is returned by a [Provider] when a service panics while registering, as connect does for
	// a procedure registered twice, or a service does for a nil dependency. The error wraps what it panicked with,
	// which for a duplicate names the procedure, and [ProvideServer] adds the server's name.
	ErrServiceRegistration = errors.New("service registration panicked")
)
