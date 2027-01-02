package dialer

import (
	"errors"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrInvalidName fails startup for a dialer or backend name that's empty or holds a character other than a
	// lowercase letter, a digit, "-" or "_", and is what [New] returns for such a dialer. The error names dialer and the
	// name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrUndeclared fails startup for an entry's backend naming no registered one, and for a field of the app's backend
	// sections whose key names none. The error names the key, or the section and its field, and the registered backends.
	ErrUndeclared = fxwiring.ErrUndeclared

	// ErrChoiceRequired fails startup for an entry with no backend when several backends are registered. The error names the
	// key and the backends.
	ErrChoiceRequired = fxwiring.ErrChoiceRequired

	// ErrNothingDeclared fails startup for an entry when no backend is registered, whatever its backend says: the app lists
	// [ProvideNative] or a backend module. The error names the key.
	ErrNothingDeclared = fxwiring.ErrNothingDeclared

	// ErrInvalidBuild fails startup for a [ProvideBackend] constructor that doesn't return a factory of a [Backend], a
	// [ProvideConfig] constructor that doesn't return a [Config], and a field of the app's backend sections of another
	// type than its backend's section. The error names the types.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild

	// ErrDuplicateBackend fails startup when two backends are registered under one name. The error carries the name.
	ErrDuplicateBackend = errors.New("duplicate backend name")

	// ErrUnknownDialer is what [Dialers.Dialer] returns for a name no entry defines, and for any name when no [Dialers] or
	// no [Config] reached what asked, because the app doesn't list [Module] or [ProvideConfig], or something they need
	// isn't provided. The error carries the name, and the dialers there are or which of those it was.
	ErrUnknownDialer = errors.New("unknown dialer")

	// ErrClosed is what a dial fails with once the app has stopped, or a [Native] has closed, and what [Dialers.Dialer]
	// returns by then for a dialer nothing had asked for. [Dialers] isn't opened again: starting an app again whose
	// clients use a dialer fails with it.
	ErrClosed = errors.New("dialer closed")
)

// dialError is why a dial through a dialer failed. It's the error directly inside the [*net.OpError] of a failed dial,
// which asks only that one whether it was a timeout.
type dialError struct {
	dialer string
	err    error
}

// Error names the dialer before the cause.
func (e *dialError) Error() string {
	return "dialer " + e.dialer + ": " + e.err.Error()
}

// Unwrap returns the cause.
func (e *dialError) Unwrap() error {
	return e.err
}

// Timeout reports whether the cause was a timeout, as the first error in its chain that can say so does.
func (e *dialError) Timeout() bool {
	t, ok := errors.AsType[interface {
		error
		Timeout() bool
	}](e.err)

	return ok && t.Timeout()
}
