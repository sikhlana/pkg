package dialer_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/dialer"
)

// errWire is the failure tests make a backend return.
var errWire = errors.New("no route out")

func TestUnknownDialerFailsWhateverAsked(t *testing.T) {
	t.Parallel()

	j := &journal{}

	var d *dialer.Dialer

	err := appErr(dialer.Module, provideWire("wire", j), provideNames("private", "partner"), useDialer(&d, "privat"))

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	require.ErrorContains(t, err, `unknown dialer: "privat"; defined: partner, private`)
	assert.Nil(t, d)
	assert.Empty(t, j.all())
}

// The ends of the errors for a dialer asked for where there's none to look among, which say where the mistake is.
const (
	noDialers = `unknown dialer: "private"; no Dialers to ask: the app doesn't list dialer.Module, or something one of ` +
		`its backends needs isn't provided`
	noConfig = `unknown dialer: "private"; no Config reached dialer: the app doesn't list dialer.ProvideConfig, or ` +
		`something its constructor needs isn't provided`
)

func TestDialerWithNoneDefined(t *testing.T) {
	t.Parallel()

	var d *dialer.Dialer

	err := appErr(dialer.Module, dialer.ProvideNative(), provideNames(), useDialer(&d, "private"))

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	assert.ErrorContains(t, err, `unknown dialer: "private"; none defined`)
}

func TestDialerWithNoConfig(t *testing.T) {
	t.Parallel()

	var d *dialer.Dialer

	err := appErr(dialer.Module, dialer.ProvideNative(), useDialer(&d, "private"))

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	assert.ErrorContains(t, err, noConfig)
}

func TestDialerWithoutTheModule(t *testing.T) {
	t.Parallel()

	var d *dialer.Dialer

	err := appErr(useDialer(&d, "private"))

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	assert.ErrorContains(t, err, noDialers)
}

func TestDialerOfAnAppWithABackendsInputMissing(t *testing.T) {
	t.Parallel()

	type needed struct{}

	var d *dialer.Dialer

	client := fx.Module("client", useDialer(&d, "private"))
	backend := dialer.ProvideBackend("wire", func(*needed) func(string, noSections) *wire {
		return func(name string, _ noSections) *wire { return &wire{name: name, journal: &journal{}} }
	})

	// fx runs the modules' invokes in the order they're listed. A client before dialer.Module asks first, for an optional
	// input fx can't build, and so leaves out.
	err := appErr(client, dialer.Module, backend, provideNames("private"))

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	require.ErrorContains(t, err, noDialers)

	err = appErr(dialer.Module, client, backend, provideNames("private"))

	require.ErrorContains(t, err, "missing type: *dialer_test.needed")
}

func TestDialerOfAnAppWithTheConfigsInputMissing(t *testing.T) {
	t.Parallel()

	type appConfig struct{ Dialers dialer.Config[noSections] }

	var d *dialer.Dialer

	client := fx.Module("client", useDialer(&d, "private"))
	config := dialer.ProvideConfig(func(c appConfig) dialer.Config[noSections] { return c.Dialers })

	for name, err := range map[string]error{
		"the client first": appErr(client, dialer.Module, dialer.ProvideNative(), config),
		"dialer first":     appErr(dialer.Module, client, dialer.ProvideNative(), config),
	} {
		require.ErrorIs(t, err, dialer.ErrUnknownDialer, name)
		assert.ErrorContains(t, err, noConfig, name)
	}
}

func TestByHandWithNoBackends(t *testing.T) {
	t.Parallel()

	dialers, err := dialer.New(dialer.Params{Lifecycle: fxtest.NewLifecycle(t)})
	require.NoError(t, err)

	_, err = dialers.Dialer("private")
	require.EqualError(t, err, `unknown dialer: "private"; none defined`)
}

func TestDialWhileTheAppIsBuilt(t *testing.T) {
	t.Parallel()

	j, addr := &journal{}, listen(t, "private")

	app := fxtest.New(t, dialer.Module,
		provideWires(map[string]*wire{"private": {name: "private", section: wireSection{Server: addr}, journal: j}}),
		provideNames("private"),
		fx.Invoke(func(p clientParams) error {
			d, err := p.Dialers.Dialer("private")
			if err != nil {
				return err
			}

			assert.Equal(t, "private", greetingThrough(t, d, "db.internal:5432", 7))

			return nil
		}))

	assert.Equal(t, []string{"dial private db.internal:5432"}, j.all(), "connected, though the app hasn't started")

	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, []string{"dial private db.internal:5432", "open private", "close private"}, j.all())
}

func TestDialerNobodyUsesIsNeverBuilt(t *testing.T) {
	t.Parallel()

	j := &journal{}

	var d *dialer.Dialer

	app := fxtest.New(t, dialer.Module, provideWire("wire", j),
		provideConfig(dialer.Config[wireSections]{
			"private": {Backends: wireSections{Wire: wireSection{Server: "a:1"}}},
			"partner": {Backends: wireSections{Wire: wireSection{Server: "b:1"}}},
		}),
		useDialer(&d, "private"))
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, []string{"build private", "open private", "close private"}, j.all())
}

func TestDialersOpenBeforeTheirClientsAndCloseAfter(t *testing.T) {
	t.Parallel()

	j, addr := &journal{}, listen(t, "private")

	app := fxtest.New(t,
		// The client comes first, since the order an app lists its modules in mustn't matter.
		fx.Invoke(func(p clientParams) error {
			d, err := p.Dialers.Dialer("private")

			p.Lifecycle.Append(fx.StartStopHook(
				func() { j.add("client starts") },
				func() {
					assert.Equal(t, "private", greetingThrough(t, d, "db.internal:5432", 7), "it still has a way out")
					j.add("client stops")
				},
			))

			return err
		}),
		dialer.Module,
		provideWires(map[string]*wire{"private": {name: "private", section: wireSection{Server: addr}, journal: j}}),
		provideNames("private"))
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, []string{
		"open private", "client starts", "dial private db.internal:5432", "client stops", "close private",
	}, j.all())
}

func TestDialersOpenAtOnce(t *testing.T) {
	t.Parallel()

	var waiting sync.WaitGroup

	waiting.Add(2)

	// Each one opens only once the other has begun to, which opening them in turn would never let happen.
	open := func(ctx context.Context) error {
		waiting.Done()

		both := make(chan struct{})

		go func() {
			defer close(both)

			waiting.Wait()
		}()

		select {
		case <-both:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	j, got := &journal{}, make([]*dialer.Dialer, 2)

	startApp(t, dialer.Module,
		provideWires(map[string]*wire{
			"private": {name: "private", journal: j, open: open},
			"partner": {name: "partner", journal: j, open: open},
		}),
		provideNames("private", "partner"),
		useDialers(got, "private", "partner"))

	assert.ElementsMatch(t, []string{"open private", "open partner"}, j.all())
}

func TestDialerThatFailsToOpenFailsStartup(t *testing.T) {
	t.Parallel()

	opened := make(chan struct{})

	j, got := &journal{}, make([]*dialer.Dialer, 3)

	app := quietApp(dialer.Module,
		provideWires(map[string]*wire{
			"good": {name: "good", journal: j, open: func(context.Context) error {
				close(opened)

				return nil
			}},
			"bad": {name: "bad", journal: j, open: func(context.Context) error {
				<-opened

				return errWire
			}},
			"slow": {name: "slow", journal: j, open: func(ctx context.Context) error {
				<-ctx.Done()

				return ctx.Err()
			}},
			"unused": {name: "unused", journal: j},
		}),
		provideNames("good", "bad", "slow", "unused"),
		useDialers(got, "good", "bad", "slow"),
		fx.Invoke(func(lc fx.Lifecycle) { lc.Append(fx.StartHook(func() { j.add("client starts") })) }))
	require.NoError(t, app.Err())

	// The slow one waits for a context that only the bad one's failure ends, so this returns well within its time.
	err := app.Start(t.Context())

	require.ErrorIs(t, err, errWire)
	require.NotErrorIs(t, err, context.Canceled, "the one that failed first is the one that's named")
	require.ErrorContains(t, err, "opening dialer bad: no route out")

	assert.ElementsMatch(t, []string{"open good", "open bad", "open slow", "close good", "close bad", "close slow"},
		j.all(), "each one built is closed once, and no client starts")

	_, err = got[0].DialContext(t.Context(), "tcp", "db.internal:5432")
	require.ErrorIs(t, err, dialer.ErrClosed)
}

func TestErrorsClosingAreReported(t *testing.T) {
	t.Parallel()

	got := make([]*dialer.Dialer, 2)

	app := quietApp(dialer.Module,
		dialer.ProvideBackend("stuck", func() func(string, noSections) *stuck {
			return func(string, noSections) *stuck { return &stuck{} }
		}),
		provideNames("a", "b"),
		useDialers(got, "a", "b"))
	require.NoError(t, app.Start(t.Context()))

	err := app.Stop(t.Context())

	require.ErrorIs(t, err, errWire)
	require.ErrorContains(t, err, "closing dialer a: no route out")
	assert.ErrorContains(t, err, "closing dialer b: no route out")
}

// stuck is a backend that fails to close.
type stuck struct{ wire }

func (*stuck) Open(context.Context) error { return nil }

func (*stuck) Close(context.Context) error { return errWire }

func TestDialAfterTheAppHasStopped(t *testing.T) {
	t.Parallel()

	j := &journal{}

	var (
		d       *dialer.Dialer
		dialers *dialer.Dialers
	)

	app := fxtest.New(
		t,
		dialer.Module,
		provideWires(
			map[string]*wire{"private": {name: "private", journal: j}, "partner": {name: "partner", journal: j}},
		),
		provideNames("private", "partner"),
		useDialer(&d, "private"),
		fx.Populate(&dialers),
	)
	app.RequireStart()
	app.RequireStop()

	_, err := d.DialContext(t.Context(), "tcp", "db.internal:5432")

	require.ErrorIs(t, err, dialer.ErrClosed)
	require.EqualError(t, err, "dial tcp db.internal:5432: dialer private: dialer closed")

	same, err := dialers.Dialer("private")
	require.NoError(t, err)
	assert.Same(t, d, same)

	_, err = dialers.Dialer("partner")
	require.ErrorIs(t, err, dialer.ErrClosed, "nothing would close a backend built now")

	_, err = dialers.Dialer("nowhere")
	require.ErrorIs(t, err, dialer.ErrUnknownDialer)

	assert.Equal(t, []string{"open private", "close private"}, j.all())
}

func TestDialersAreNotOpenedAgain(t *testing.T) {
	t.Parallel()

	j := &journal{}

	var d *dialer.Dialer

	app := quietApp(dialer.Module, provideWires(map[string]*wire{"private": {name: "private", journal: j}}),
		provideNames("private"), useDialer(&d, "private"))
	require.NoError(t, app.Start(t.Context()))
	require.NoError(t, app.Stop(t.Context()))

	require.ErrorIs(t, app.Start(t.Context()), dialer.ErrClosed)
	assert.Equal(t, []string{"open private", "close private"}, j.all())

	unused := quietApp(dialer.Module, dialer.ProvideNative(), provideNames("private"))

	for range 2 {
		require.NoError(t, unused.Start(t.Context()), "an app whose clients use no dialer can start again")
		require.NoError(t, unused.Stop(t.Context()))
	}
}

func TestDialerAskedForAfterStart(t *testing.T) {
	t.Parallel()

	j := &journal{}

	var dialers *dialer.Dialers

	app := fxtest.New(t, dialer.Module,
		provideWires(map[string]*wire{
			"private": {name: "private", section: wireSection{Server: listen(t, "private")}, journal: j},
		}),
		provideNames("private"),
		fx.Populate(&dialers))
	app.RequireStart()

	d, err := dialers.Dialer("private")
	require.NoError(t, err)
	assert.Equal(t, "private", greetingThrough(t, d, "db.internal:5432", 7))

	app.RequireStop()

	assert.Equal(t, []string{"dial private db.internal:5432", "close private"}, j.all(),
		"its first dial is its proof, and it's closed like any other")
}

func TestManyAskForOneDialerAtOnce(t *testing.T) {
	t.Parallel()

	j := &journal{}

	var dialers *dialer.Dialers

	startApp(t, dialer.Module, provideWire("wire", j),
		provideConfig(dialer.Config[wireSections]{
			"private": {Backends: wireSections{Wire: wireSection{Server: listen(t, "private")}}},
		}),
		fx.Populate(&dialers))

	const callers = 50

	var wg sync.WaitGroup

	got, errs := make([]*dialer.Dialer, callers), make([]error, callers)

	for i := range callers {
		wg.Go(func() {
			d, err := dialers.Dialer("private")
			if err != nil {
				errs[i] = err

				return
			}

			got[i] = d

			conn, err := d.DialContext(t.Context(), "tcp", "db.internal:5432")
			if err != nil {
				errs[i] = err

				return
			}

			errs[i] = conn.Close()
		})
	}

	wg.Wait()

	require.NoError(t, errors.Join(errs...))

	builds := 0

	for _, event := range j.all() {
		if event == "build private" {
			builds++
		}
	}

	assert.Equal(t, 1, builds)

	for _, d := range got {
		assert.Same(t, got[0], d)
	}
}

func TestFailedBuildIsTriedAgain(t *testing.T) {
	t.Parallel()

	var (
		dialers *dialer.Dialers
		tries   int
	)

	startApp(t, dialer.Module,
		dialer.ProvideBackend("wire", func() func(string, noSections) (dialer.Backend, error) {
			return func(string, noSections) (dialer.Backend, error) {
				tries++

				return nil, errWire
			}
		}),
		provideNames("private"),
		fx.Populate(&dialers))

	for range 2 {
		d, err := dialers.Dialer("private")
		require.ErrorIs(t, err, errWire)
		require.Nil(t, d)
	}

	assert.Equal(t, 2, tries)
}

func TestByHand(t *testing.T) {
	t.Parallel()

	j, lc := &journal{}, fxtest.NewLifecycle(t)

	dialers, err := dialer.New(dialer.Params{Lifecycle: lc, Backends: map[string]dialer.Backend{
		"private": &wire{name: "private", section: wireSection{Server: listen(t, "private")}, journal: j},
		"unused":  &wire{name: "unused", journal: j},
	}})
	require.NoError(t, err)

	d, err := dialers.Dialer("private")
	require.NoError(t, err)

	_, err = dialers.Dialer("privat")
	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	require.ErrorContains(t, err, "defined: private, unused")

	lc.RequireStart()
	assert.Equal(t, "private", greetingThrough(t, d, "db.internal:5432", 7))
	lc.RequireStop()

	_, err = d.DialContext(t.Context(), "tcp", "db.internal:5432")
	require.ErrorIs(t, err, dialer.ErrClosed)

	events := j.all()
	require.Len(t, events, 4)
	assert.Equal(t, []string{"open private", "dial private db.internal:5432"}, events[:2])
	assert.ElementsMatch(t, []string{"close private", "close unused"}, events[2:],
		"every backend it was given is closed, and only what's asked for is opened")
}

func TestByHandWithInvalidNames(t *testing.T) {
	t.Parallel()

	_, err := dialer.New(dialer.Params{Lifecycle: fxtest.NewLifecycle(t), Backends: map[string]dialer.Backend{
		"Private": &wire{}, "": &wire{}, "ok": &wire{},
	}})

	require.ErrorIs(t, err, dialer.ErrInvalidName)
	assert.EqualError(t, err, "invalid name: dialer: \"\"\ninvalid name: dialer: \"Private\"")
}

// dialing returns what a dial of db.internal:5432 through a dialer named private returns when its backend does dial.
func dialing(
	ctx context.Context,
	t *testing.T,
	dial func(ctx context.Context, network, addr string) (net.Conn, error),
) error {
	t.Helper()

	dialers, err := dialer.New(dialer.Params{
		Lifecycle: fxtest.NewLifecycle(t),
		Backends:  map[string]dialer.Backend{"private": &wire{name: "private", journal: &journal{}, dial: dial}},
	})
	require.NoError(t, err)

	d, err := dialers.Dialer("private")
	require.NoError(t, err)

	conn, err := d.DialContext(ctx, "tcp", "db.internal:5432")
	require.Nil(t, conn)

	return err
}

func failing(err error) func(context.Context, string, string) (net.Conn, error) {
	return func(context.Context, string, string) (net.Conn, error) { return nil, err }
}

func TestRefusedDial(t *testing.T) {
	t.Parallel()

	addr := refused(t)

	err := dialing(t.Context(), t, func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	})

	require.ErrorIs(t, err, syscall.ECONNREFUSED)
	require.EqualError(t, err, "dial tcp db.internal:5432: dialer private: dial tcp "+addr+
		": connect: connection refused")

	// What's asserted on is the error itself, as go-redis does, not one it wraps.
	op, ok := err.(*net.OpError) //nolint:errorlint // see above.
	require.True(t, ok)
	assert.Equal(t, "dial", op.Op)
	assert.Equal(t, "tcp", op.Net)
	assert.Equal(t, "tcp", op.Addr.Network())
	assert.Equal(t, "db.internal:5432", op.Addr.String())
	assert.False(t, op.Timeout())
}

func TestFailedDialIsATimeoutOnlyWhenTheBackendsErrorWas(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"a plain error":              {errWire, false},
		"a refusal":                  {&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}, false},
		"a deadline":                 {os.ErrDeadlineExceeded, true},
		"a context's deadline":       {context.DeadlineExceeded, true},
		"a timeout in an OpError":    {&net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}, true},
		"a timeout wrapped in words": {fmt.Errorf("connecting to the bastion: %w", os.ErrDeadlineExceeded), true},
	} {
		err := dialing(t.Context(), t, failing(tc.err))

		netErr, ok := errors.AsType[net.Error](err)
		require.True(t, ok, name)
		assert.Equal(t, tc.want, netErr.Timeout(), name)
		assert.ErrorIs(t, err, tc.err, name)
	}
}

func TestDialWhoseContextEnds(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	err := dialing(ctx, t, func(ctx context.Context, _, _ string) (net.Conn, error) {
		cancel()

		<-ctx.Done()

		return nil, ctx.Err()
	})

	require.ErrorIs(t, err, context.Canceled)
	require.EqualError(t, err, "dial tcp db.internal:5432: dialer private: context canceled")
}

func TestDialWhoseContextEndsWithAnotherErrorFromTheBackend(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := dialing(ctx, t, failing(errWire))

	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, errWire)
	require.EqualError(t, err, "dial tcp db.internal:5432: dialer private: context canceled: no route out")

	expired, cancelExpired := context.WithTimeout(t.Context(), 0)
	defer cancelExpired()

	err = dialing(expired, t, failing(errWire))

	require.ErrorIs(t, err, context.DeadlineExceeded)

	netErr, ok := errors.AsType[net.Error](err)
	require.True(t, ok)
	assert.True(t, netErr.Timeout(), "a direct dial past its deadline is a timeout")
}

func TestConnectionIsTheBackendsOwn(t *testing.T) {
	t.Parallel()

	a, b := net.Pipe()

	dialers, err := dialer.New(dialer.Params{
		Lifecycle: fxtest.NewLifecycle(t),
		Backends: map[string]dialer.Backend{"private": &wire{
			name: "private", journal: &journal{},
			dial: func(context.Context, string, string) (net.Conn, error) { return a, nil },
		}},
	})
	require.NoError(t, err)

	d, err := dialers.Dialer("private")
	require.NoError(t, err)

	conn, err := d.DialContext(t.Context(), "tcp", "db.internal:5432")
	require.NoError(t, err)
	assert.Same(t, a, conn, "drivers look for the methods of the connection they get")

	require.NoError(t, conn.Close())

	_, err = b.Read(make([]byte, 1))
	require.ErrorIs(t, err, io.EOF)
}
