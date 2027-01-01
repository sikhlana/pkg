package socks5dialer_test

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/socks5/socks5dialer"
)

// backends is an app's struct of backend sections.
type backends struct {
	SOCKS5 socks5dialer.Config `mapstructure:"socks5" validate:"-"`
}

// client is a client of an app's, which dials through the dialer private.
type client struct{ dial *dialer.Dialer }

// clientParams is newClient's input.
type clientParams struct {
	fx.In

	Dialers *dialer.Dialers `optional:"true"`
}

func newClient(p clientParams) (*client, error) {
	d, err := p.Dialers.Dialer("private")
	if err != nil {
		return nil, err
	}

	return &client{dial: d}, nil
}

// app is what every app here lists: the real modules, and the dialer private with cfg as its socks5 section.
func app(cfg socks5dialer.Config, l *logs, opts ...fx.Option) fx.Option {
	return fx.Options(
		fx.NopLogger,
		fx.Supply(l.logger()),
		dialer.Module,
		socks5dialer.Module,
		dialer.ProvideConfig(func() dialer.Config[backends] {
			return dialer.Config[backends]{"private": {Backends: backends{SOCKS5: cfg}}}
		}),
		fx.Provide(newClient),
		fx.Options(opts...),
	)
}

func TestModuleConnectsAnAppsClients(t *testing.T) {
	t.Parallel()

	p := startProxy(t, "app", "s3cret")
	path := writePassword(t, "s3cret")
	cfg := socks5dialer.Config{Addr: p.addr, User: "app"}
	require.NoError(t, cfg.Password.UnmarshalText([]byte("file://"+path)))

	var (
		l logs
		c *client
	)

	a := fxtest.New(t, app(cfg, &l, fx.Populate(&c)))

	accepted, _ := p.connections()
	assert.Zero(t, accepted, "building the app opens nothing")

	a.RequireStart()

	conn, err := c.dial.DialContext(t.Context(), "tcp", net.JoinHostPort("db.internal", greeter(t)))
	require.NoError(t, err)
	requireGreeted(t, conn)
	require.NoError(t, conn.Close())
	assert.Contains(t, l.String(), "socks5 password loaded", "the app's logger has it")

	p.refuse("secrets.internal")

	_, err = c.dial.DialContext(t.Context(), "tcp", "secrets.internal:5432")
	require.ErrorContains(t, err, "dial tcp secrets.internal:5432: dialer private: ")
	require.ErrorContains(t, err, "connection not allowed by ruleset")

	a.RequireStop()

	_, err = c.dial.DialContext(t.Context(), "tcp", "db.internal:5432")
	require.ErrorIs(t, err, dialer.ErrClosed)
}

func TestModuleFailsStartupWhenTheProxyIsDown(t *testing.T) {
	t.Parallel()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, ln.Close())

	var l logs

	a := fx.New(app(socks5dialer.Config{Addr: ln.Addr().String()}, &l, fx.Invoke(func(*client) {})))
	require.NoError(t, a.Err())

	err = a.Start(t.Context())
	require.ErrorContains(t, err, "opening dialer private")
	require.ErrorContains(t, err, ln.Addr().String())
}

func TestModuleReportsItsSectionUnderTheOperatorsKey(t *testing.T) {
	t.Parallel()

	cfg := socks5dialer.Config{Password: configvalue.Literal("s3cret")}

	var l logs

	err := fx.New(app(cfg, &l, fx.Invoke(func(*client) {}))).Err()
	require.ErrorContains(t, err, "dialers.private.socks5.addr")
	require.ErrorContains(t, err, "dialers.private.socks5.password")
	assert.NotContains(t, err.Error(), "s3cret")

	require.NoError(t, fx.New(app(cfg, &l)).Err(), "nothing uses it")

	require.NoError(t, cfg.Password.UnmarshalText([]byte("file://"+t.TempDir()+"/missing")))
	cfg.Addr, cfg.User = "vpn.internal:1080", "app"
	require.ErrorContains(t, fx.New(app(cfg, &l, fx.Invoke(func(*client) {}))).Err(), "dialers.private.socks5.password")
}
