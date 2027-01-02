package dialer_test

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/nettest"

	"go.saifmahmud.name/pkg/dialer"
)

var _ dialer.Backend = (*dialer.Native)(nil)

// nativeDialer returns a dialer on the native backend of a running app.
func nativeDialer(t *testing.T) *dialer.Dialer {
	t.Helper()

	var d *dialer.Dialer

	startApp(t, dialer.Module, dialer.ProvideNative(), provideNames("private"), useDialer(&d, "private"))

	return d
}

func TestNativeConnectionsKeepTheContract(t *testing.T) {
	t.Parallel()

	d := nativeDialer(t)

	nettest.TestConn(t, func() (net.Conn, net.Conn, func(), error) {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			return nil, nil, nil, err
		}

		defer ln.Close()

		near, err := d.DialContext(t.Context(), "tcp", ln.Addr().String())
		if err != nil {
			return nil, nil, nil, err
		}

		far, err := ln.Accept()
		if err != nil {
			return nil, nil, nil, err
		}

		return near, far, func() {
			_ = near.Close()
			_ = far.Close()
		}, nil
	})
}

func TestNativeRemoteAddressLeadsBack(t *testing.T) {
	t.Parallel()

	d := nativeDialer(t)
	addr := listen(t, "the same")
	_, port, err := net.SplitHostPort(addr)
	require.NoError(t, err)

	conn, err := d.DialContext(t.Context(), "tcp4", net.JoinHostPort("localhost", port))
	require.NoError(t, err)

	defer conn.Close()

	assert.Equal(t, "the same", greetingThrough(t, d, conn.RemoteAddr().String(), 8))
}

func TestNativeOfAnAppWithASectionForIt(t *testing.T) {
	t.Parallel()

	type sections struct {
		Native struct{} `mapstructure:"native" validate:"-"`
	}

	var d *dialer.Dialer

	startApp(t, dialer.Module, dialer.ProvideNative(),
		provideFile[sections](t, "dialers:\n  private:\n    backend: native\n"),
		useDialer(&d, "private"))

	assert.Equal(t, "hello", greetingThrough(t, d, listen(t, "hello"), 5))
}

func TestNativeDialsNothingOnceClosed(t *testing.T) {
	t.Parallel()

	n, addr := dialer.NewNative(), listen(t, "hello")

	conn, err := n.DialContext(t.Context(), "tcp", addr)
	require.NoError(t, err, "it needn't be opened")
	require.NoError(t, conn.Close())

	require.NoError(t, n.Close(t.Context()))

	conn, err = n.DialContext(t.Context(), "tcp", addr)
	require.ErrorIs(t, err, dialer.ErrClosed)
	assert.Nil(t, conn)
}

func TestNativeClosingEndsADialUnderWay(t *testing.T) {
	t.Parallel()

	n, dialled := dialer.NewNative(), make(chan error, 1)
	resolving := dialer.StallNative(n)

	go func() {
		_, err := n.DialContext(t.Context(), "tcp", "db.internal:5432")

		dialled <- err
	}()

	<-resolving

	require.NoError(t, n.Close(t.Context()))
	require.ErrorIs(t, <-dialled, dialer.ErrClosed)
}

func TestNativeDialEndsWithItsContext(t *testing.T) {
	t.Parallel()

	n, dialled := dialer.NewNative(), make(chan error, 1)
	resolving := dialer.StallNative(n)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go func() {
		_, err := n.DialContext(ctx, "tcp", "db.internal:5432")

		dialled <- err
	}()

	<-resolving

	cancel()

	err := <-dialled
	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, dialer.ErrClosed)
}
