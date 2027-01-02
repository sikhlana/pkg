package sshfilesystem

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"

	"github.com/spf13/afero"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// Params is [New]'s input beside the disk's own.
type Params struct {
	fx.In

	// Provider connects to the server.
	Provider sshclient.Provider

	// Logger receives a record of each reconnect. Nil, or none in the graph, discards them.
	Logger *slog.Logger `optional:"true"`
}

// Driver is the sftp driver: a [filesystem.Driver] that keeps a disk's files in a directory on an SFTP server, over one
// SSH connection, which every call and every open file shares. Once it's lost, the next call makes it again, and calls
// made meanwhile wait for the same attempt. Nothing reconnects in the background, and no call is sent again after a
// loss, since the server may have done what it was asked. One that creates something may be asked for again when the server
// has refused it. Build one with [New].
//
// A mistake is told by the error, whatever little the server says, as [filesystem.Driver] asks. A call that's cut off
// matches [ErrConnectionLost]. One waiting for a server that has gone silent fails once the keepalive counts the
// connection as lost, and every call still waiting ends when the disk closes, which also ends the files still open.
//
// The mode a file or a directory is created with isn't sent, so the server's own settings decide it, and others on the
// server may be able to read a file meant for its owner. Chmod is sent, and says when the server refuses. A symbolic link
// that leads out of the root is followed: only the server can confine its users, with a chroot.
type Driver struct {
	name     string
	root     string
	spec     sshclient.Spec
	settings Settings
	connect  sshclient.Provider
	logger   *slog.Logger

	// link is the way to the server while the driver is open.
	link *link
}

// New returns the driver of the disk name over the section cfg, for [filesystem.New]; [Module] builds its own. It connects
// nothing. It fails with every problem with cfg, each under its key, and with s's.
func New(name string, cfg Config, s Settings, p Params) (*Driver, error) {
	if err := configvalidator.Validate(&cfg); err != nil {
		return nil, err //nolint:wrapcheck // filesystem puts them under the operator's key, and only as they are
	}

	if err := s.check(); err != nil {
		return nil, err
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Driver{
		name:     name,
		root:     path.Clean(cfg.Root),
		spec:     sshclient.Spec{Config: cfg.Client, Settings: s.Settings},
		settings: s,
		connect:  p.Provider,
		logger:   logger,
	}, nil
}

// Open connects to the server, starts SFTP and looks for the root, which has to be a directory that's there. It fails as
// soon as ctx ends, and closes what it had opened, or opens later, then.
func (d *Driver) Open(ctx context.Context) (afero.Fs, error) {
	l := newLink(d)
	opened := &files{link: l}
	checked := make(chan error, 1)

	l.running.Go(func() { checked <- opened.checkRoot() })

	var err error

	select {
	case err = <-checked:
	case <-ctx.Done():
		err = fmt.Errorf("waiting for the sftp server: %w", contextError(ctx))
	}

	if err != nil {
		_ = l.close(ctx) // What's left of it ends by itself.

		return nil, err
	}

	d.link = l

	return opened, nil
}

// Close ends an attempt to connect, and the connection with every call and file on it. It returns by the time ctx ends.
func (d *Driver) Close(ctx context.Context) error {
	return d.link.close(ctx)
}

// contextError returns an error for a context that has ended, matching both its error and its cause.
func contextError(ctx context.Context) error {
	err, cause := ctx.Err(), context.Cause(ctx)

	if errors.Is(cause, err) {
		return cause
	}

	return fmt.Errorf("%w: %w", err, cause)
}
