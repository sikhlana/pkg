package dialer_test

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/dialer"
)

// journal records what an app's backends and clients did, in order.
type journal struct {
	mu     sync.Mutex
	events []string
}

func (j *journal) add(event string) {
	j.mu.Lock()
	defer j.mu.Unlock()

	j.events = append(j.events, event)
}

func (j *journal) all() []string {
	j.mu.Lock()
	defer j.mu.Unlock()

	return slices.Clone(j.events)
}

// wireSection is the section of the tests' own backend.
type wireSection struct {
	// Server is the address of the server every name on the far side reaches.
	Server string `mapstructure:"server" validate:"required"`
}

// wire is a backend of the tests' own, which journals what's asked of it. Whatever it dials reaches its section's
// server, so a connection that arrives there went through it.
type wire struct {
	name    string
	section wireSection
	journal *journal

	// open and dial replace what Open and DialContext do, when they're set.
	open func(ctx context.Context) error
	dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

func (w *wire) Open(ctx context.Context) error {
	w.journal.add("open " + w.name)

	if w.open == nil {
		return nil
	}

	return w.open(ctx)
}

func (w *wire) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	w.journal.add("dial " + w.name + " " + addr)

	if w.dial != nil {
		return w.dial(ctx, network, addr)
	}

	return (&net.Dialer{}).DialContext(ctx, network, w.section.Server)
}

func (w *wire) Close(context.Context) error {
	w.journal.add("close " + w.name)

	return nil
}

// provideWire registers the tests' backend under name, journalling each one it builds.
func provideWire(name string, j *journal) fx.Option {
	return dialer.ProvideBackend(name, func() func(string, wireSection) (dialer.Backend, error) {
		return func(dialerName string, section wireSection) (dialer.Backend, error) {
			if err := configvalidator.Validate(&section); err != nil {
				return nil, err
			}

			j.add("build " + dialerName)

			return &wire{name: dialerName, section: section, journal: j}, nil
		}
	})
}

// provideWires registers, as the backend wire, the backends the test built, by the dialer's name.
func provideWires(wires map[string]*wire) fx.Option {
	return dialer.ProvideBackend("wire", func() func(string, struct{}) *wire {
		return func(name string, _ struct{}) *wire { return wires[name] }
	})
}

// wireSections is the sections of an app listing the tests' backend as wire.
type wireSections struct {
	Wire wireSection `mapstructure:"wire" validate:"-"`
}

// noSections is the sections of an app whose backends take none.
type noSections struct{}

// provideConfig gives Module cfg as the app's dialers.
func provideConfig[S any](cfg dialer.Config[S]) fx.Option {
	return dialer.ProvideConfig(func() dialer.Config[S] { return cfg })
}

// provideNames gives Module an entry under each name, with nothing in it.
func provideNames(names ...string) fx.Option {
	cfg := dialer.Config[noSections]{}

	for _, name := range names {
		cfg[name] = dialer.EntryConfig[noSections]{}
	}

	return provideConfig(cfg)
}

// provideFile gives Module the dialers section of a YAML config file holding text, loaded as an app loads it.
func provideFile[S any](t *testing.T, text string) fx.Option {
	t.Helper()

	type appConfig struct {
		Dialers dialer.Config[S] `mapstructure:"dialers"`
	}

	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(text), 0o600))

	return fx.Options(
		configloader.Provide(configloader.Options[appConfig]{Name: "app", Filename: file}),
		dialer.ProvideConfig(func(c appConfig) dialer.Config[S] { return c.Dialers }),
	)
}

// clientParams is what a client takes from the graph, as the client modules do.
type clientParams struct {
	fx.In

	Dialers   *dialer.Dialers `optional:"true"`
	Lifecycle fx.Lifecycle
}

// useDialers asks for each named dialer while the app is built, as its clients do, filling got in order.
func useDialers(got []*dialer.Dialer, names ...string) fx.Option {
	return fx.Invoke(func(p clientParams) error {
		for i, name := range names {
			d, err := p.Dialers.Dialer(name)
			if err != nil {
				return err
			}

			got[i] = d
		}

		return nil
	})
}

// useDialer asks for the named dialer while the app is built, filling got.
func useDialer(got **dialer.Dialer, name string) fx.Option {
	return fx.Invoke(func(p clientParams) error {
		d, err := p.Dialers.Dialer(name)
		*got = d

		return err
	})
}

// startApp starts an app of opts, stopped when the test ends.
func startApp(t *testing.T, opts ...fx.Option) {
	t.Helper()

	app := fxtest.New(t, opts...)

	app.RequireStart()
	t.Cleanup(app.RequireStop)
}

// appErr returns the error building an app of opts.
func appErr(opts ...fx.Option) error {
	return quietApp(opts...).Err()
}

// quietApp returns an app of opts, for a test in which it fails.
func quietApp(opts ...fx.Option) *fx.App {
	return fx.New(append([]fx.Option{fx.NopLogger}, opts...)...)
}

// listen returns a server that greets every connection with greeting and then echoes, and its address.
func listen(t *testing.T, greeting string) string {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	var conns sync.WaitGroup

	conns.Go(func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}

			conns.Go(func() {
				defer conn.Close()

				_, _ = io.Copy(conn, io.MultiReader(strings.NewReader(greeting), conn))
			})
		}
	})

	t.Cleanup(func() {
		_ = ln.Close()

		conns.Wait()
	})

	return ln.Addr().String()
}

// refused returns an address nothing listens on.
func refused(t *testing.T) string {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, ln.Close())

	return ln.Addr().String()
}

// greetingThrough dials addr through d, and returns the n bytes its server greets with.
func greetingThrough(t *testing.T, d *dialer.Dialer, addr string, n int) string {
	t.Helper()

	conn, err := d.DialContext(t.Context(), "tcp", addr)
	require.NoError(t, err)

	defer func() { require.NoError(t, conn.Close()) }()

	greeting := make([]byte, n)
	_, err = io.ReadFull(conn, greeting)
	require.NoError(t, err)

	return string(greeting)
}
