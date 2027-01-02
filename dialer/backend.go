package dialer

import (
	"context"
	"net"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// backendKind is the kind an entry's backend is chosen among, in errors.
const backendKind = "backend"

// backends registers the backends dialers run on, in the group group:"dialer:backend::registered".
var backends = fxwiring.FactoriesOf[Backend](wiring, backendKind, ErrDuplicateBackend)

// Backend is one way out of the process, which a dialer's connections take. [Dialers] builds one for each dialer in
// use. Building one opens nothing.
type Backend interface {
	// Open proves that the way out works, within ctx, and returns as soon as ctx ends. [Dialers] calls it at most once,
	// as the app starts, perhaps after a dial has connected already. An error fails startup, and [Backend.Close] still
	// follows.
	Open(ctx context.Context) error

	// DialContext connects to addr, making whatever connection of its own it needs first. It's called from many
	// goroutines, before, during and after [Backend.Open]. It returns as soon as ctx ends, with an error matching ctx's,
	// and leaves host names to be resolved on the far side. An address that fails doesn't affect the next dial.
	//
	// The connection outlives ctx, which bounds the dial alone and which callers end as soon as the dial returns. It
	// keeps [net.Conn]'s contract in full: deadlines, reads, writes and a close at once, and a close that ends a
	// waiting call. The error for a passed deadline matches [os.ErrDeadlineExceeded]. The connection's remote address,
	// dialled through the same backend, reaches the same server.
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)

	// Close releases what the backend holds, returning by the time ctx ends. [Dialers] calls it once, whether or not
	// [Backend.Open] was called or succeeded, except in an app that fails before its dialers' turn to start, which never
	// calls it, since fx stops only what had started: what a dial connected by then lasts until the process ends. It ends
	// an attempt to connect, and may end the connections still open. A dial after it fails.
	Close(ctx context.Context) error
}

// ProvideBackend registers the backend name, which an entry's backend key may then choose. constructor can take anything fx
// can supply, and returns a factory, optionally followed by an error: a func taking a dialer's name and the section its
// entry holds under name, of the backend's own section type, and returning the dialer's backend, any type implementing
// [Backend], optionally followed by an error. The factory checks its section, and runs once for each dialer something
// asks for, given a zero section when the app's [Config] names none for it. A problem configvalidator finds in the
// section fails whatever asked, under the section's key.
//
// anns are applied to constructor after ProvideBackend's own, and are for its inputs; one that tags the result fails
// startup with fx's error. An invalid name fails startup with [ErrInvalidName], a name registered twice with
// [ErrDuplicateBackend], and a constructor of another shape with [ErrInvalidBuild].
func ProvideBackend(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return backends.Provide(name, constructor, anns...)
}
