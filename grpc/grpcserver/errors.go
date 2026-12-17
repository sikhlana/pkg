package grpcserver

import (
	"errors"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrInvalidName fails startup for a [ProvideServer] or [ProvideInterceptor] given an empty name, or one with a
	// character other than a lowercase letter, a digit, "-" or "_". The error carries the name. It's fxwiring's
	// sentinel, so it also matches another module's invalid name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrInvalidBuild fails startup, in every command, for a [ProvideServer] constructor that isn't a func returning a
	// [Spec], optionally followed by an error, such as one returning the [Config]. The error names the server and the
	// types. It's fxwiring's sentinel, so it also matches another module's invalid build.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild

	// ErrUnknownServer fails startup for a [ProvideInterceptor] naming no server [ProvideServer] provided. The error
	// carries the name.
	ErrUnknownServer = errors.New("unknown server")

	// ErrServiceRegistration is returned by a [Provider] when a service panics while registering, as connect does for
	// a procedure registered twice, or a service does for a nil dependency. The error wraps what it panicked with,
	// which for a duplicate names the procedure, and [ProvideServer] adds the server's name.
	ErrServiceRegistration = errors.New("service registration panicked")
)
