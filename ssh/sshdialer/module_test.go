package sshdialer_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/ssh/sshclient"
	"go.saifmahmud.name/pkg/ssh/sshdialer"
)

// backends is an app's struct of backend sections.
type backends struct {
	SSH sshclient.Config `mapstructure:"ssh" validate:"-"`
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

// app is what every app here lists: the real modules, and the dialer private with cfg as its ssh section.
func app(cfg sshclient.Config, l *logs, opts ...fx.Option) fx.Option {
	return fx.Options(
		fx.NopLogger,
		fx.Supply(l.logger()),
		sshclient.Module,
		dialer.Module,
		sshdialer.Module,
		dialer.ProvideConfig(func() dialer.Config[backends] {
			return dialer.Config[backends]{"private": {Backends: backends{SSH: cfg}}}
		}),
		fx.Provide(newClient),
		fx.Options(opts...),
	)
}

func TestModuleConnectsAnAppsClients(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.resolve("db.internal:5432", greeter(t))

	var (
		l logs
		c *client
	)

	a := fxtest.New(t, app(s.config(t), &l, fx.Populate(&c)))

	accepted, _ := s.seen()
	assert.Zero(t, accepted, "building the app opens nothing")

	a.RequireStart()

	_, clients := s.seen()
	assert.Equal(t, 1, clients, "startup proves the dialer")

	conn, err := c.dial.DialContext(t.Context(), "tcp", "db.internal:5432")
	require.NoError(t, err)
	requireGreeted(t, conn)

	s.restart()
	requireLost(t, conn)

	conn, err = c.dial.DialContext(t.Context(), "tcp", "db.internal:5432")
	require.NoError(t, err)
	requireGreeted(t, conn)
	require.Len(t, l.reconnects(t), 1, "the app's logger has it")

	a.RequireStop()

	_, err = c.dial.DialContext(t.Context(), "tcp", "db.internal:5432")
	require.ErrorIs(t, err, dialer.ErrClosed)
}

func TestModuleRefusesAServerWithAnotherKeyAtStartup(t *testing.T) {
	t.Parallel()

	s := startServer(t)

	var l logs

	a := fx.New(app(s.configKnowing(t, newKey(t)), &l, fx.Invoke(func(*client) {})))
	require.NoError(t, a.Err())

	err := a.Start(t.Context())
	require.ErrorIs(t, err, sshclient.ErrHostKeyChanged)
	require.ErrorContains(t, err, "opening dialer private")
	assert.Zero(t, s.offered(), "no credentials were sent")
}

func TestModuleReportsItsSectionUnderTheOperatorsKey(t *testing.T) {
	t.Parallel()

	cfg := startServer(t).config(t)
	cfg.User = ""

	var l logs

	err := fx.New(app(cfg, &l, fx.Invoke(func(*client) {}))).Err()
	require.ErrorContains(t, err, "dialers.private.ssh.user")

	require.NoError(t, fx.New(app(cfg, &l)).Err(), "nothing uses it")
}

func TestModuleTakesTheDevelopersSettings(t *testing.T) {
	t.Parallel()

	short := sshdialer.Settings{ConnectTimeout: 300 * time.Millisecond}

	for name, settings := range map[string]fx.Option{
		"WithSettings": sshdialer.WithSettings(short),
		"AsSettings":   fx.Provide(sshdialer.AsSettings(func() sshdialer.Settings { return short })),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := startServer(t)
			s.answers.shut()

			var l logs

			a := fx.New(app(s.config(t), &l, settings, fx.Invoke(func(*client) {})))
			require.NoError(t, a.Err())

			ctx, cancel := context.WithTimeout(t.Context(), eventually)
			defer cancel()

			require.ErrorContains(t, a.Start(ctx), "no connection within 300ms")
		})
	}
}

func TestModuleRefusesANegativeSetting(t *testing.T) {
	t.Parallel()

	for field, settings := range map[string]sshclient.Settings{
		"Settings.ConnectTimeout":    {ConnectTimeout: -time.Second},
		"Settings.KeepAliveInterval": {KeepAliveInterval: -time.Second},
	} {
		t.Run(field, func(t *testing.T) {
			t.Parallel()

			var l logs

			cfg := startServer(t).config(t)
			bad := sshdialer.Settings{Settings: settings}

			// Nothing uses the dialer, and it still doesn't wait for something to.
			require.ErrorContains(t, fx.New(app(cfg, &l, sshdialer.WithSettings(bad))).Err(), field)

			_, err := sshdialer.New("private", cfg, bad, sshdialer.Params{})
			require.ErrorContains(t, err, field)
		})
	}
}

func TestTwoDialersGoThroughTheirOwnServers(t *testing.T) {
	t.Parallel()

	first, second := startServer(t), startServer(t)

	var d *dialer.Dialers

	a := fxtest.New(t,
		sshclient.Module,
		dialer.Module,
		sshdialer.Module,
		dialer.ProvideConfig(func() dialer.Config[backends] {
			return dialer.Config[backends]{
				"private": {Backends: backends{SSH: first.config(t)}},
				"partner": {Backends: backends{SSH: second.config(t)}},
			}
		}),
		fx.Populate(&d),
	)
	a.RequireStart()

	// One name, and a server of its own behind it on each side.
	for name, s := range map[string]*server{"private": first, "partner": second} {
		s.resolve("db.internal:5432", greeter(t))

		through, err := d.Dialer(name)
		require.NoError(t, err)

		var conn net.Conn

		conn, err = through.DialContext(t.Context(), "tcp", "db.internal:5432")
		require.NoError(t, err)
		requireGreeted(t, conn)

		_, clients := s.seen()
		assert.Equal(t, 1, clients, name)
	}

	a.RequireStop()
}
