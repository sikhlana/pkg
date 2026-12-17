package httpserver

import (
	"errors"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrNegativeTimeout reports a negative timeout: the Config's shutdown_timeout, under its key, or one of the
	// Settings' timeouts, under its field path, such as Settings.ReadTimeout.
	ErrNegativeTimeout = errors.New("timeout must not be negative")

	// ErrNegativeDrainDelay is returned by a Provider handed a negative [Settings.DrainDelay], under the field path
	// Settings.DrainDelay.
	ErrNegativeDrainDelay = errors.New("drain delay must not be negative")

	// ErrNilHandler is returned by a Provider handed a nil handler, or a nil pointer or func behind the interface,
	// rather than serving http.DefaultServeMux, and fails startup for a ProvideServer constructor whose Spec has none,
	// naming the server.
	ErrNilHandler = errors.New("nil handler")

	// ErrNotListening is returned by Server.Serve on a server that isn't listening: Listen hasn't bound it, or it's
	// been closed.
	ErrNotListening = errors.New("server is not listening")

	// ErrAlreadyListening is returned by Server.Listen on a server that has already bound a listener.
	ErrAlreadyListening = errors.New("server is already listening")

	// ErrAlreadyServing is returned by Server.Serve while another call is serving the same server.
	ErrAlreadyServing = errors.New("server is already serving")

	// ErrNotServing is returned by Server.Ready on a server that isn't serving: it hasn't started, or Serve has
	// returned.
	ErrNotServing = errors.New("server is not serving")

	// ErrDraining is returned by Server.Ready from the moment the server's serve context ends until Serve returns,
	// through its drain delay and its drain.
	ErrDraining = errors.New("server is draining")

	// ErrShutdownTimeout is returned by Server.Serve when connections were still active once the shutdown timeout
	// passed, and were closed. It doesn't match context.DeadlineExceeded, so a run that ended by deadline still
	// reports the requests it cut.
	ErrShutdownTimeout = errors.New("shutdown timeout exceeded")

	// ErrUnknownServer fails startup for a ProvideMiddleware or ProvideRunner naming no server ProvideServer provided.
	// The error carries the name.
	ErrUnknownServer = errors.New("unknown server")

	// ErrInvalidName fails startup for a [ProvideServer], [ProvideMiddleware] or [ProvideRunner] given an empty name,
	// or one with a character other than a lowercase letter, a digit, "-" or "_". The error carries the name. It's
	// fxwiring's sentinel, so it also matches another module's invalid name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrInvalidBuild fails startup for a [ProvideServer] constructor that isn't a func returning a [Spec], optionally
	// followed by an error, such as one returning the Config or a pointer to a Spec. The error names the server and
	// the types. It's fxwiring's sentinel, so it also matches another module's invalid build.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild
)
