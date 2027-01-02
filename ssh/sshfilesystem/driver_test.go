package sshfilesystem_test

import (
	"context"
	"net"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/filesystem"
	"go.saifmahmud.name/pkg/ssh/sshclient"
	"go.saifmahmud.name/pkg/ssh/sshfilesystem"
	"go.saifmahmud.name/pkg/testing/filesystemtest"
)

var _ filesystem.Driver = (*sshfilesystem.Driver)(nil)

// build returns the driver of the disk uploads over cfg, logging to l.
func build(t *testing.T, cfg sshfilesystem.Config, s sshfilesystem.Settings, l *logs) *sshfilesystem.Driver {
	t.Helper()

	d, err := sshfilesystem.New("uploads", cfg, s, sshfilesystem.Params{
		Provider: sshclient.NewProvider(sshclient.ProviderParams{Logger: l.logger()}),
		Logger:   l.logger(),
	})
	require.NoError(t, err)

	return d
}

// through returns a provider of connections that wrap has put something around.
func through(wrap func(conn net.Conn) net.Conn) sshclient.Provider {
	connect := sshclient.NewProvider(sshclient.ProviderParams{})

	return func(ctx context.Context, spec sshclient.Spec, opts ...sshclient.Option) (*sshclient.Client, error) {
		return connect(ctx, spec, append(opts, sshclient.WithDialContext(
			func(ctx context.Context, network, addr string) (net.Conn, error) {
				conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}

				return wrap(conn), nil
			},
		))...)
	}
}

// open opens d, and closes it when the test ends.
func open(t *testing.T, d *sshfilesystem.Driver) afero.Fs {
	t.Helper()

	files, err := d.Open(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close(context.WithoutCancel(t.Context())) })

	return files
}

func TestDriverKeepsFilesystemsContract(t *testing.T) {
	t.Parallel()

	filesystemtest.Conformance(t, func(t *testing.T) filesystem.Driver {
		t.Helper()

		return build(t, startServer(t).config(t), sshfilesystem.Settings{}, &logs{})
	})
}
