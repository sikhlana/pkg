package sshfilesystem_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/filesystem"
	"go.saifmahmud.name/pkg/ssh/sshclient"
	"go.saifmahmud.name/pkg/ssh/sshfilesystem"
)

// drivers is an app's struct of driver sections.
type drivers struct {
	SFTP sshfilesystem.Config `mapstructure:"sftp" validate:"-"`
}

// receipts keeps an app's receipts on the disk uploads.
type receipts struct{ disk *filesystem.FS }

// receiptsParams is newReceipts's input.
type receiptsParams struct {
	fx.In

	Disks *filesystem.Disks
}

func newReceipts(p receiptsParams) (*receipts, error) {
	disk, err := p.Disks.Disk("uploads")
	if err != nil {
		return nil, err
	}

	return &receipts{disk: disk}, nil
}

// app is what every app here lists: the real modules, and the disk uploads with cfg as its sftp section.
func app(cfg sshfilesystem.Config, l *logs, opts ...fx.Option) fx.Option {
	return fx.Options(
		fx.NopLogger,
		fx.Supply(l.logger()),
		sshclient.Module,
		filesystem.Module,
		filesystem.ProvideDisk("uploads"),
		sshfilesystem.Module,
		filesystem.ProvideConfig(func() filesystem.Config[drivers] {
			return filesystem.Config[drivers]{"uploads": {Driver: "sftp", Drivers: drivers{SFTP: cfg}}}
		}),
		fx.Provide(newReceipts),
		fx.Options(opts...),
	)
}

func TestModuleKeepsAnAppsDiskOnAServer(t *testing.T) {
	t.Parallel()

	s := startServer(t)

	var (
		l logs
		r *receipts
	)

	a := fxtest.New(t, app(s.config(t), &l, fx.Populate(&r)))
	assert.Zero(t, s.seen(), "building the app opens nothing")

	for started := range 2 {
		a.RequireStart()
		assert.Equal(t, 2*started+1, s.seen(), "startup proves the disk")

		require.NoError(t, r.disk.WriteReader("2027/42.txt", strings.NewReader("paid")))
		assert.Equal(t, "paid", s.held(t, "2027/42.txt"))

		s.set(func(s *server) { s.endSessions() })
		s.requireNoConnections(t) // The disk closes its own side once it knows.

		got, err := r.disk.ReadFile("/2027/42.txt")
		require.NoError(t, err)
		assert.Equal(t, "paid", string(got))
		require.Eventually(t, func() bool { return len(l.reconnects(t)) == started+1 }, eventually, poll)

		a.RequireStop()
		s.requireNoConnections(t)

		_, err = r.disk.ReadFile("2027/42.txt")
		require.ErrorIs(t, err, filesystem.ErrNotStarted)
	}
}

func TestModuleReportsItsSectionUnderTheOperatorsKey(t *testing.T) {
	t.Parallel()

	cfg := minimal()
	cfg.Root = ""
	cfg.Client.User = ""

	var l logs

	err := fx.New(app(cfg, &l, fx.Invoke(func(*receipts) {}))).Err()
	require.ErrorContains(t, err, "filesystem.uploads.sftp.root")
	require.ErrorContains(t, err, "filesystem.uploads.sftp.client.user")

	require.NoError(t, fx.New(app(cfg, &l)).Err(), "nothing uses it")
}

func TestModuleFailsStartupWithoutTheRoot(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	require.NoError(t, os.Remove(s.root))

	var l logs

	a := fx.New(app(s.config(t), &l, fx.Invoke(func(*receipts) {})))
	require.NoError(t, a.Err())

	err := a.Start(t.Context())
	require.ErrorContains(t, err, "uploads")
	require.ErrorContains(t, err, s.root)
	require.NoDirExists(t, s.root)
	s.requireNoConnections(t)
}

func TestModuleTakesTheDevelopersSettings(t *testing.T) {
	t.Parallel()

	short := sshfilesystem.Settings{ConnectTimeout: 300 * time.Millisecond}

	for name, settings := range map[string]fx.Option{
		"WithSettings": sshfilesystem.WithSettings(short),
		"AsSettings": fx.Provide(
			sshfilesystem.AsSettings(func() sshfilesystem.Settings { return short }),
		),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := startServer(t)
			s.when(fxInit, stall)

			var l logs

			a := fx.New(app(s.config(t), &l, settings, fx.Invoke(func(*receipts) {})))
			require.NoError(t, a.Err())

			ctx, cancel := context.WithTimeout(t.Context(), eventually)
			defer cancel()

			require.ErrorContains(t, a.Start(ctx), "no answer within 300ms")
		})
	}
}

func TestModuleRefusesANegativeSetting(t *testing.T) {
	t.Parallel()

	var l logs

	// Nothing uses the disk, and it still doesn't wait for something to.
	err := fx.New(app(minimal(), &l,
		sshfilesystem.WithSettings(sshfilesystem.Settings{KeepAliveInterval: -time.Second}))).Err()
	require.ErrorContains(t, err, "Settings.KeepAliveInterval")
}
