package httpserver_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"io/fs"
	"log" //nolint:depguard // the test proves nothing reaches the standard library's log output
	"log/slog"
	"math"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestBuiltServerIsNotListening(t *testing.T) {
	t.Parallel()

	s := build(t, httpserver.Spec{Config: httpserver.Config{Host: "127.0.0.1"}, Handler: ok}, nil)

	assert.Nil(t, s.Addr())
	assert.NoError(t, s.Close())
}

func TestServeBeforeListen(t *testing.T) {
	t.Parallel()

	s := build(t, httpserver.Spec{Config: httpserver.Config{Host: "127.0.0.1"}, Handler: ok}, nil)

	require.ErrorIs(t, s.Serve(t.Context()), httpserver.ErrNotListening)
	assert.Nil(t, s.Addr())
}

func TestListenTwice(t *testing.T) {
	t.Parallel()

	s := listening(t, httpserver.Spec{Handler: ok})

	require.ErrorIs(t, s.Listen(t.Context()), httpserver.ErrAlreadyListening)

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	status, body := get(t, s.Addr())
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "ok", body)

	cancel()
	require.NoError(t, waitFor(t, done))
}

func TestServeTwice(t *testing.T) {
	t.Parallel()

	s := listening(t, httpserver.Spec{Handler: ok})

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	// The first request proves the first Serve has taken over the listener.
	status, _ := get(t, s.Addr())
	require.Equal(t, http.StatusOK, status)

	require.ErrorIs(t, s.Serve(t.Context()), httpserver.ErrAlreadyServing)
	require.NoError(t, s.Close(), "a no-op while serving")

	status, _ = get(t, s.Addr())
	assert.Equal(t, http.StatusOK, status)

	cancel()
	require.NoError(t, waitFor(t, done))

	require.ErrorIs(t, s.Serve(t.Context()), httpserver.ErrNotListening, "not reusable once served")
}

func TestCloseReleasesAnUnservedListener(t *testing.T) {
	t.Parallel()

	s := listening(t, httpserver.Spec{Handler: ok})
	addr := s.Addr().String()

	require.NoError(t, s.Close())
	require.NoError(t, s.Close(), "a second Close is a no-op")

	var lc net.ListenConfig

	l, err := lc.Listen(t.Context(), "tcp", addr)
	require.NoError(t, err, "the address is free again")
	require.NoError(t, l.Close())

	require.ErrorIs(t, s.Serve(t.Context()), httpserver.ErrNotListening)
	require.ErrorIs(t, s.Listen(t.Context()), httpserver.ErrAlreadyListening)
}

func TestListenOnATakenAddress(t *testing.T) {
	t.Parallel()

	taken := listening(t, httpserver.Spec{Handler: ok})
	s := build(t, httpserver.Spec{Config: hostPort(t, taken.Addr()), Handler: ok}, nil)

	err := s.Listen(t.Context())

	require.Error(t, err)
	assert.Contains(t, err.Error(), taken.Addr().String())
	assert.Nil(t, s.Addr())
}

// blocking returns a handler that signals entered when a request arrives, then answers once release is closed or
// the request's context ends.
func blocking(entered chan<- struct{}, release <-chan struct{}) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}

		select {
		case <-release:
			_, _ = io.WriteString(w, "done")
		case <-r.Context().Done():
		}
	})
}

func TestDrainFinishesInTime(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	s := listening(
		t,
		httpserver.Spec{
			Config:  httpserver.Config{ShutdownTimeout: 5 * time.Second},
			Handler: blocking(entered, release),
		},
	)
	addr := s.Addr()

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	type result struct {
		status int
		body   string
		err    error
	}

	results := make(chan result, 1)

	go func() {
		status, body, err := fetch(t.Context(), addr)

		results <- result{status, body, err}
	}()

	<-entered
	cancel()

	assert.Eventually(t, func() bool { return refused(t.Context(), addr) },
		5*time.Second, 10*time.Millisecond, "new connections are refused while draining")

	close(release)

	got := <-results
	assert.Equal(t, result{http.StatusOK, "done", nil}, got)
	require.NoError(t, waitFor(t, done))
}

func TestDrainRunsOutOfTime(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{}, 1)
	release := make(chan struct{})

	t.Cleanup(func() { close(release) })

	s := listening(
		t,
		httpserver.Spec{
			Config:  httpserver.Config{ShutdownTimeout: 50 * time.Millisecond},
			Handler: blocking(entered, release),
		},
	)
	addr := s.Addr()

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	failed := make(chan error, 1)

	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr.String(), nil)
		if err != nil {
			failed <- err

			return
		}

		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}

		failed <- err
	}()

	<-entered
	cancel()

	err := waitFor(t, done)
	require.ErrorIs(t, err, httpserver.ErrShutdownTimeout)
	require.NotErrorIs(t, err, context.DeadlineExceeded, "kernelrun would read a deadline as a clean end")
	assert.Error(t, waitFor(t, failed), "the connection was closed under the request")
}

func TestServeReturnsAListenerFailure(t *testing.T) {
	t.Parallel()

	s := listening(t, httpserver.Spec{Handler: ok})
	done := serving(t.Context(), s)

	status, _ := get(t, s.Addr())
	require.Equal(t, http.StatusOK, status)

	require.NoError(t, httpserver.BreakListener(s))

	err := waitFor(t, done)
	require.ErrorIs(t, err, net.ErrClosed)
	assert.NotErrorIs(t, err, httpserver.ErrShutdownTimeout)
}

// tlsServer builds and binds a TLS server for pair on 127.0.0.1:0, serving until the end of the test.
func tlsServer(t *testing.T, pair keyPair, logger *slog.Logger, settings httpserver.Settings) *httpserver.Server {
	t.Helper()

	return serveTLS(t, httpserver.Config{
		Host: "127.0.0.1",
		TLS:  tlsconfig.ServerConfig{Enabled: true, Cert: fileURI(pair.CertFile), Key: fileURI(pair.KeyFile)},
	}, logger, settings)
}

// serveTLS builds and binds a server for cfg, which enables TLS, and settings, serving the request's protocol until the
// end of the test.
func serveTLS(
	t *testing.T,
	cfg httpserver.Config,
	logger *slog.Logger,
	settings httpserver.Settings,
) *httpserver.Server {
	t.Helper()

	s := build(t, httpserver.Spec{Config: cfg, Settings: settings, Handler: http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, r.Proto)
		},
	)}, logger)

	require.NoError(t, s.Listen(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	t.Cleanup(func() {
		cancel()
		<-done
	})

	return s
}

// handshake dials the server at addr over TLS with cfg and returns the connection's state.
func handshake(t *testing.T, addr net.Addr, cfg *tls.Config) tls.ConnectionState {
	t.Helper()

	d := tls.Dialer{Config: cfg}

	conn, err := d.DialContext(t.Context(), "tcp", addr.String())
	require.NoError(t, err)

	defer conn.Close()

	tlsConn, isTLS := conn.(*tls.Conn)
	require.True(t, isTLS)

	return tlsConn.ConnectionState()
}

func TestTLSNegotiatesHTTP2(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)
	s := tlsServer(t, ca.issue(t, t.TempDir()), nil, httpserver.Settings{})

	state := handshake(t, s.Addr(), ca.clientConfig("h2", "http/1.1"))

	assert.Equal(t, "h2", state.NegotiatedProtocol)
}

func TestTLSServesHTTP1(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)
	s := tlsServer(t, ca.issue(t, t.TempDir()), nil, httpserver.Settings{})

	state := handshake(t, s.Addr(), ca.clientConfig("http/1.1"))
	assert.Equal(t, "http/1.1", state.NegotiatedProtocol)

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: ca.clientConfig("http/1.1")}}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+s.Addr().String(), nil)
	require.NoError(t, err)

	resp, err := client.Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "HTTP/1.1", string(body))
}

// rotate writes next's key pair over pair's files.
func rotate(t *testing.T, next, pair keyPair) {
	t.Helper()

	for _, f := range [][2]string{{next.CertFile, pair.CertFile}, {next.KeyFile, pair.KeyFile}} {
		contents, err := os.ReadFile(f[0])
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(f[1], contents, 0o600))
	}
}

// servedSerial returns the serial of the certificate the server at addr presents to a client trusting ca.
func servedSerial(t *testing.T, addr net.Addr, ca authority) *big.Int {
	t.Helper()

	return handshake(t, addr, ca.clientConfig()).PeerCertificates[0].SerialNumber
}

func TestTLSReloadInterval(t *testing.T) {
	t.Parallel()

	t.Run("a short interval", func(t *testing.T) {
		t.Parallel()

		ca := newAuthority(t)
		first := ca.issue(t, t.TempDir())
		s := tlsServer(t, first, nil, httpserver.Settings{TLSReloadInterval: 100 * time.Millisecond})

		assert.Equal(t, first.Cert.SerialNumber, servedSerial(t, s.Addr(), ca))

		second := ca.issue(t, t.TempDir())
		rotate(t, second, first)
		time.Sleep(100 * time.Millisecond)

		assert.Equal(t, second.Cert.SerialNumber, servedSerial(t, s.Addr(), ca))
	})

	t.Run("no interval set", func(t *testing.T) {
		t.Parallel()

		ca := newAuthority(t)
		first := ca.issue(t, t.TempDir())
		s := tlsServer(t, first, nil, httpserver.Settings{})

		rotate(t, ca.issue(t, t.TempDir()), first)

		assert.Equal(t, first.Cert.SerialNumber, servedSerial(t, s.Addr(), ca))
	})

	t.Run("through a decoration", func(t *testing.T) {
		t.Parallel()

		ca := newAuthority(t)
		first := ca.issue(t, t.TempDir())
		second := ca.issue(t, t.TempDir())
		cfg := plain()
		cfg.TLS = tlsconfig.ServerConfig{
			Enabled: true,
			Cert:    fileURI(first.CertFile),
			Key:     fileURI(first.KeyFile),
		}

		var (
			built  atomic.Int32
			served []*big.Int
		)

		dial := func(ctx context.Context, addr net.Addr) error {
			conn, err := (&tls.Dialer{Config: ca.clientConfig()}).DialContext(ctx, "tcp", addr.String())
			if err != nil {
				return err
			}

			served = append(served, conn.(*tls.Conn).ConnectionState().PeerCertificates[0].SerialNumber)

			return conn.Close()
		}

		err := run(t,
			shared(slog.New(slog.DiscardHandler), configs{"api": cfg},
				provideSettings("api", httpserver.Settings{TLSReloadInterval: 100 * time.Millisecond}),
				passOn(&built),
			),
			httpserver.ProvideRunner("api"),
			probe(func(ctx context.Context, s servers) error {
				if err := dial(ctx, s.API.Addr()); err != nil {
					return err
				}

				rotate(t, second, first)
				time.Sleep(100 * time.Millisecond)

				return dial(ctx, s.API.Addr())
			}),
		)
		require.NoError(t, err)
		assert.Equal(t, int32(1), built.Load(), "the decoration built api")
		assert.Equal(t, []*big.Int{first.Cert.SerialNumber, second.Cert.SerialNumber}, served)
	})

	t.Run("a negative interval", func(t *testing.T) {
		t.Parallel()

		pair := newAuthority(t).issue(t, t.TempDir())

		_, err := httpserver.NewProvider(httpserver.ProviderParams{})(httpserver.Spec{Config: httpserver.Config{
			TLS: tlsconfig.ServerConfig{
				Enabled: true,
				Cert:    fileURI(pair.CertFile),
				Key:     fileURI(pair.KeyFile),
			},
		}, TLSReloadInterval: -time.Second, Handler: http.NotFoundHandler()})
		require.ErrorIs(t, err, tlsconfig.ErrNegativeReloadInterval)

		violation, found := errors.AsType[*configvalidator.Error](err)
		require.True(t, found)
		assert.Equal(t, "Settings.TLSReloadInterval", violation.Key)
	})
}

func TestPlaintextServesHTTP1Only(t *testing.T) {
	t.Parallel()

	s := listening(t, httpserver.Spec{Handler: answerProto})

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	_, body := get(t, s.Addr())
	assert.Equal(t, "HTTP/1.1", body)

	_, err := protoOf(t.Context(), priorKnowledge(), s.Addr())
	require.Error(t, err, "cleartext HTTP/2 isn't served")

	assert.True(t, answersPrefaceOverHTTP1(t, s.Addr()), "the HTTP/2 preface is answered as an HTTP/1.1 request")
	assert.Nil(t, httpserver.HTTPServer(t.Context(), s).Protocols, "net/http's default protocols")

	cancel()
	require.NoError(t, waitFor(t, done))
}

// protoServers is the grpc and api servers a test runner injects.
type protoServers struct {
	fx.In

	GRPC *httpserver.Server `name:"httpserver:server:grpc"`
	API  *httpserver.Server `name:"httpserver:server:api"`
}

func TestSettingsEnableUnencryptedHTTP2ForTheirServerAlone(t *testing.T) {
	t.Parallel()

	provideProto := func(name string, unencryptedHTTP2 bool) fx.Option {
		return httpserver.ProvideServer(name, func(c configs) httpserver.Spec {
			return httpserver.Spec{
				Config:           c[name],
				UnencryptedHTTP2: unencryptedHTTP2,
				Handler:          answerProto,
			}
		})
	}

	var (
		grpcProto, apiHTTP1 string
		grpcErr, apiErr     error
	)

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"grpc": plain(), "api": plain()},
			provideProto("grpc", true),
			provideProto("api", false),
		),
		httpserver.ProvideRunner("grpc"),
		httpserver.ProvideRunner("api"),
		kernelrun.ProvideRunner("probe", func(s protoServers) kernelrun.Func {
			return func(ctx context.Context) error {
				grpcProto, grpcErr = protoOf(ctx, priorKnowledge(), s.GRPC.Addr())
				_, apiErr = protoOf(ctx, priorKnowledge(), s.API.Addr())

				var err error

				_, apiHTTP1, err = fetch(ctx, s.API.Addr())

				return err
			}
		}),
	)

	require.NoError(t, err)
	require.NoError(t, grpcErr)
	assert.Equal(t, "HTTP/2.0", grpcProto, "grpc serves prior-knowledge HTTP/2")
	require.Error(t, apiErr, "api doesn't")
	assert.Equal(t, "HTTP/1.1", apiHTTP1)
}

func TestLogsTheLifecycle(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	s := build(t, httpserver.Spec{Config: httpserver.Config{Host: "127.0.0.1"}, Handler: ok}, slog.New(rec))

	require.NoError(t, s.Listen(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	cancel()
	require.NoError(t, waitFor(t, done))

	listening, found := rec.find("http server listening")
	require.True(t, found)
	assert.Equal(t, slog.LevelInfo, listening.Level)
	assert.Equal(t, s.Addr().String(), listening.Attrs["address"])
	assert.NotEqual(t, "127.0.0.1:0", listening.Attrs["address"], "the real port")

	draining, found := rec.find("http server draining")
	require.True(t, found)
	assert.Equal(t, slog.LevelInfo, draining.Level)
	assert.Equal(t, "0s", draining.Attrs["drain_delay"])

	stopped, found := rec.find("http server stopped")
	require.True(t, found)
	assert.Equal(t, slog.LevelDebug, stopped.Level)
}

// TestLogsAFailedHandshakeAtDebug swaps the standard library's log output, so it doesn't run in parallel.
func TestLogsAFailedHandshakeAtDebug(t *testing.T) {
	var stdlog bytes.Buffer

	prev := log.Writer()

	log.SetOutput(&stdlog)
	t.Cleanup(func() { log.SetOutput(prev) })

	rec := newRecorder()
	ca := newAuthority(t)
	s := tlsServer(t, ca.issue(t, t.TempDir()), slog.New(rec), httpserver.Settings{})

	var d net.Dialer

	conn, err := d.DialContext(t.Context(), "tcp", s.Addr().String())
	require.NoError(t, err)

	_, err = io.WriteString(conn, "hello, server\r\n\r\n")
	require.NoError(t, err)

	_, _ = io.Copy(io.Discard, conn)
	require.NoError(t, conn.Close())

	assert.Eventually(t, func() bool {
		for _, r := range rec.all() {
			if r.Level == slog.LevelDebug && strings.Contains(r.Message, "TLS handshake error") {
				return true
			}
		}

		return false
	}, 5*time.Second, 10*time.Millisecond)

	assert.Empty(t, stdlog.String())
}

func TestServeReleasesTheListenerWhenTLSFailsToStart(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)
	pair := ca.issue(t, t.TempDir())

	s := build(t, httpserver.Spec{Config: httpserver.Config{
		Host: "127.0.0.1",
		TLS:  tlsconfig.ServerConfig{Enabled: true, Cert: fileURI(pair.CertFile), Key: fileURI(pair.KeyFile)},
	}, Handler: ok}, nil)

	require.NoError(t, s.Listen(t.Context()))

	addr := s.Addr().String()

	httpserver.DropCertificates(s)
	require.Error(t, s.Serve(t.Context()), "ServeTLS fails loading a key pair from empty file names")

	var lc net.ListenConfig

	l, err := lc.Listen(t.Context(), "tcp", addr)
	require.NoError(t, err, "the address is free again")
	require.NoError(t, l.Close())
}

// valueKey keys the value TestRequestContextsCarryServeValues puts in Serve's context.
type valueKey struct{}

func TestRequestContextsCarryServeValues(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{}, 1)
	seen := make(chan any, 1)
	cancelled := make(chan bool, 1)
	release := make(chan struct{})

	s := listening(
		t,
		httpserver.Spec{Config: httpserver.Config{ShutdownTimeout: 5 * time.Second}, Handler: http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				seen <- r.Context().Value(valueKey{})

				entered <- struct{}{}

				<-release

				cancelled <- r.Context().Err() != nil

				_, _ = io.WriteString(w, "done")
			},
		)},
	)

	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), valueKey{}, "from serve"))
	done := serving(ctx, s)
	results := make(chan error, 1)

	go func() {
		_, _, err := fetch(t.Context(), s.Addr())

		results <- err
	}()

	<-entered
	assert.Equal(t, "from serve", <-seen)

	cancel()
	close(release)

	assert.False(t, <-cancelled, "ending Serve's context drains the request rather than cancelling it")
	require.NoError(t, waitFor(t, results))
	require.NoError(t, waitFor(t, done))
}

func TestUnusedServerIsNotBuilt(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	broken := httpserver.Config{
		Host: "127.0.0.1",
		TLS: tlsconfig.ServerConfig{
			Enabled: true,
			Cert:    fileURI(filepath.Join(t.TempDir(), "missing.crt")),
			Key:     fileURI(filepath.Join(t.TempDir(), "missing.key")),
		},
	}

	require.NoError(
		t,
		run(t, shared(slog.New(slog.DiscardHandler), configs{"api": broken}, provide("api", &calls)), idle),
	)
	assert.Zero(t, calls.Load())
}

func TestInjectedServerDoesNotBind(t *testing.T) {
	t.Parallel()

	var (
		calls atomic.Int32
		got   servers
	)

	app := fxtest.New(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain()}, provide("api", &calls)),
		fx.Invoke(func(s servers) { got = s }),
	)
	app.RequireStart()

	require.NotNil(t, got.API)
	assert.Nil(t, got.API.Addr(), "no socket")
	assert.Equal(t, int32(1), calls.Load())

	app.RequireStop()
}

func TestDuplicateServerNameFailsStartup(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(
		fx.NopLogger,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain()}, provide("api", &calls), provide("api", &calls)),
		fx.Invoke(func(servers) {}),
	)

	require.Error(t, app.Err())
}

func TestRecordsCarryTheServerName(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	ca := newAuthority(t)
	pair := ca.issue(t, t.TempDir())

	secure := plain()
	secure.TLS = tlsconfig.ServerConfig{
		Enabled: true,
		Cert:    fileURI(pair.CertFile),
		Key:     fileURI(pair.KeyFile),
	}

	var calls atomic.Int32

	err := run(t,
		shared(slog.New(rec), configs{"api": secure}, provide("api", &calls)),
		httpserver.ProvideRunner("api"),
		probe(func(ctx context.Context, s servers) error {
			var d net.Dialer

			conn, err := d.DialContext(ctx, "tcp", s.API.Addr().String())
			if err != nil {
				return err
			}

			_, _ = io.WriteString(conn, "hello, server\r\n\r\n")
			_, _ = io.Copy(io.Discard, conn)
			_ = conn.Close()

			assert.Eventually(t, func() bool { return handshakeRecord(rec) != nil }, 5*time.Second, 10*time.Millisecond)

			return nil
		}),
	)
	require.NoError(t, err)

	listening, found := rec.find("http server listening")
	require.True(t, found)
	assert.Equal(t, "api", listening.Attrs["server"])

	draining, found := rec.find("http server draining")
	require.True(t, found)
	assert.Equal(t, "api", draining.Attrs["server"])

	handshake := handshakeRecord(rec)
	require.NotNil(t, handshake)
	assert.Equal(t, slog.LevelDebug, handshake.Level)
	assert.Equal(t, "api", handshake.Attrs["server"])

	loaded, found := rec.find("tls server key pair loaded")
	require.True(t, found)
	assert.Equal(t, "api", loaded.Attrs["server"], "tlsconfig's records carry the name too")
}

func TestNilHandlerFailsStartup(t *testing.T) {
	t.Parallel()

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{},
			httpserver.ProvideServer("api", func() httpserver.Spec {
				return httpserver.Spec{Config: plain()}
			}),
		),
		httpserver.ProvideRunner("api"),
	)

	require.ErrorIs(t, err, httpserver.ErrNilHandler)
	assert.Contains(t, err.Error(), `server "api"`)
}

func TestNilPointerHandlerFailsStartup(t *testing.T) {
	t.Parallel()

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{},
			httpserver.ProvideServer("api", func() httpserver.Spec {
				var h *pointerHandler

				return httpserver.Spec{Config: plain(), Handler: h}
			}),
		),
		httpserver.ProvideRunner("api"),
	)

	require.ErrorIs(t, err, httpserver.ErrNilHandler)
	assert.Contains(t, err.Error(), `server "api"`)
}

func TestBuildFailuresNameTheServer(t *testing.T) {
	t.Parallel()

	broken := plain()
	broken.TLS = tlsconfig.ServerConfig{
		Enabled: true,
		Cert:    fileURI(filepath.Join(t.TempDir(), "missing.crt")),
		Key:     fileURI(filepath.Join(t.TempDir(), "missing.key")),
	}

	var calls atomic.Int32

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"admin": broken}, provide("admin", &calls)),
		httpserver.ProvideRunner("admin"),
	)

	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.Contains(t, err.Error(), `building server "admin"`)
}

func TestConstructorErrorFailsStartup(t *testing.T) {
	t.Parallel()

	errHandler := errors.New("handler unavailable")

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{},
			httpserver.ProvideServer("api", func() (httpserver.Spec, error) {
				return httpserver.Spec{}, errHandler
			}),
		),
		httpserver.ProvideRunner("api"),
	)

	require.ErrorIs(t, err, errHandler)
}

// handshakeRecord returns net/http's record of a failed TLS handshake, or nil.
func handshakeRecord(rec *recorder) *record {
	for _, r := range rec.all() {
		if strings.Contains(r.Message, "TLS handshake error") {
			return &r
		}
	}

	return nil
}

func TestAServerNamedBuilt(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"built": plain()}, provide("built", &calls)),
		httpserver.ProvideRunner("built"),
		probe(func(context.Context, servers) error { return nil }),
	)

	require.NoError(t, err, "the name can't collide with the module's private tags")
	assert.Equal(t, int32(1), calls.Load())
}

// statusWriter remembers the status a handler wrote.
type statusWriter struct {
	http.ResponseWriter

	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// recording decorates the app's Provider, as an app adding metrics would: it wraps every server's handler to record
// each response's status in tr, and passes the build's options on.
func recording(tr *trail) fx.Option {
	return fx.Decorate(func(p httpserver.Provider) httpserver.Provider {
		return func(spec httpserver.Spec, opts ...httpserver.Option) (*httpserver.Server, error) {
			h := spec.Handler
			spec.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
				h.ServeHTTP(sw, r)
				tr.add(strconv.Itoa(sw.status))
			})

			return p(spec, opts...)
		}
	})
}

func TestADecorationOfTheProviderReachesEveryServer(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	var calls atomic.Int32

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain(), "admin": plain()},
			provide("api", &calls),
			provide("admin", &calls),
			recording(tr),
		),
		httpserver.ProvideRunner("api"),
		httpserver.ProvideRunner("admin"),
		probe(func(ctx context.Context, s servers) error {
			if _, _, err := fetch(ctx, s.API.Addr()); err != nil {
				return err
			}

			_, _, err := fetch(ctx, s.Admin.Addr())

			return err
		}),
	)

	require.NoError(t, err)
	assert.Equal(t, []string{"200", "200"}, tr.all(), "one request to each server")
}

func TestADecorationWrapsOutsideTheMiddleware(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	var calls atomic.Int32

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain()},
			provide("api", &calls),
			httpserver.ProvideMiddleware("api", func() httpserver.Middleware {
				return httpserver.MiddlewareFunc(func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
					w.WriteHeader(http.StatusUnauthorized)
				})
			}),
			recording(tr),
		),
		httpserver.ProvideRunner("api"),
		probe(func(ctx context.Context, s servers) error {
			status, _, err := fetch(ctx, s.API.Addr())
			assert.Equal(t, http.StatusUnauthorized, status)

			return err
		}),
	)

	require.NoError(t, err)
	assert.Equal(t, []string{"401"}, tr.all(), "the decoration saw the request the middleware answered")
}

func TestTheNameSurvivesADecoration(t *testing.T) {
	t.Parallel()

	rec := newRecorder()

	var calls atomic.Int32

	err := run(t,
		shared(slog.New(rec), configs{"api": plain()}, provide("api", &calls), recording(&trail{})),
		httpserver.ProvideRunner("api"),
		probe(func(context.Context, servers) error { return nil }),
	)

	require.NoError(t, err)

	listening, found := rec.find("http server listening")
	require.True(t, found)
	assert.Equal(t, "api", listening.Attrs["server"])
}

func TestADecorationInASiblingModuleReachesNoServer(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	var calls atomic.Int32

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain()},
			fx.Module("api", provide("api", &calls)),
			fx.Module("metrics", recording(tr)),
		),
		httpserver.ProvideRunner("api"),
		probe(func(ctx context.Context, s servers) error {
			_, _, err := fetch(ctx, s.API.Addr())

			return err
		}),
	)

	require.NoError(t, err)
	assert.Empty(t, tr.all(), "fx scopes a decoration to its own module and the modules inside it")
}

func TestADecorationInAnEnclosingModuleReachesItsServers(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	var calls atomic.Int32

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain()},
			fx.Module("app", recording(tr), fx.Module("api", provide("api", &calls))),
		),
		httpserver.ProvideRunner("api"),
		probe(func(ctx context.Context, s servers) error {
			_, _, err := fetch(ctx, s.API.Addr())

			return err
		}),
	)

	require.NoError(t, err)
	assert.Equal(t, []string{"200"}, tr.all())
}

// cloudflare trusts Cloudflare's ranges, of which cloudflareEdge is one address.
var cloudflare = httpserver.Config{
	Host:           "127.0.0.1",
	TrustedProxies: clientip.TrustedProxies{Cloudflare: true},
}

const cloudflareEdge = "172.68.1.1:443"

func TestServerResolvesTheClientIPBehindATrustedProxyChain(t *testing.T) {
	t.Parallel()

	s := build(t, httpserver.Spec{Config: cloudflare, Handler: answerClientIP}, nil)

	assert.Equal(t, "203.0.113.7", through(t, s, cloudflareEdge, "6.6.6.6, 203.0.113.7, 172.68.1.1"))
}

func TestServerResolvesTheClientIPFromTheOutermostMiddleware(t *testing.T) {
	t.Parallel()

	var (
		got  servers
		seen atomic.Value
	)

	app := fxtest.New(t,
		shared(
			slog.New(slog.DiscardHandler),
			configs{"api": cloudflare},
			httpserver.ProvideServer("api", func(c configs) httpserver.Spec {
				return httpserver.Spec{Config: c["api"], Handler: ok}
			}),
			httpserver.ProvideMiddleware("api", func() httpserver.OrderedMiddleware {
				return httpserver.Ordered(math.MinInt, httpserver.MiddlewareFunc(
					func(w http.ResponseWriter, r *http.Request, next http.Handler) {
						seen.Store(clientip.FromRequest(r))
						next.ServeHTTP(w, r)
					},
				))
			}),
		),
		fx.Invoke(func(s servers) { got = s }),
	)
	app.RequireStart()

	assert.Equal(t, "ok", through(t, got.API, cloudflareEdge, "203.0.113.7"))
	assert.Equal(t, "203.0.113.7", seen.Load())

	app.RequireStop()
}

func TestServerGivesAHandlerThatReplacedTheContextTheRemoteAddress(t *testing.T) {
	t.Parallel()

	s := build(
		t,
		httpserver.Spec{Config: cloudflare, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			before := clientip.FromRequest(r)
			replaced := r.WithContext(context.Background()) //nolint:usetesting // the replacement the scenario tests
			after := clientip.FromRequest(replaced)

			_, _ = io.WriteString(w, before+" "+after)
		})},
		nil,
	)

	assert.Equal(t, "203.0.113.7 172.68.1.1", through(t, s, cloudflareEdge, "203.0.113.7"))
}

func TestServerTrustedProxiesApplyPerServer(t *testing.T) {
	t.Parallel()

	var public, internal *httpserver.Server

	spec := func(cfg httpserver.Config) func() httpserver.Spec {
		return func() httpserver.Spec { return httpserver.Spec{Config: cfg, Handler: answerClientIP} }
	}

	app := fxtest.New(t,
		httpserver.Module,
		httpserver.ProvideServer("public", spec(cloudflare)),
		httpserver.ProvideServer("internal", spec(httpserver.Config{Host: "127.0.0.1"})),
		fx.Invoke(fx.Annotate(
			func(p, i *httpserver.Server) { public, internal = p, i },
			fx.ParamTags(httpserver.NameTag("public"), httpserver.NameTag("internal")),
		)),
	)
	app.RequireStart()

	assert.Equal(t, "203.0.113.7", through(t, public, cloudflareEdge, "203.0.113.7"))
	assert.Equal(t, "172.68.1.1", through(t, internal, cloudflareEdge, "203.0.113.7"))

	app.RequireStop()
}

func TestServerResolvesTheClientIPWhileServing(t *testing.T) {
	t.Parallel()

	s := listening(
		t,
		httpserver.Spec{
			Config:  httpserver.Config{TrustedProxies: clientip.TrustedProxies{Loopback: true}},
			Handler: answerClientIP,
		},
	)

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+s.Addr().String()+"/", nil)
	require.NoError(t, err)

	req.Header.Set("X-Forwarded-For", "203.0.113.7")

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, "203.0.113.7", string(body))

	cancel()
	require.NoError(t, waitFor(t, done))
}

func TestDrainDelayKeepsAccepting(t *testing.T) {
	t.Parallel()

	const delay = 2 * time.Second

	s := listening(t, httpserver.Spec{DrainDelay: delay, Handler: ok})
	addr := s.Addr()

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	require.Eventually(t, func() bool { return s.Ready() == nil }, 5*time.Second, time.Millisecond)

	stopped := time.Now()

	cancel()

	// At once, so the request has the whole delay to finish in, however busy the machine is.
	require.Eventually(t, func() bool { return errors.Is(s.Ready(), httpserver.ErrDraining) },
		5*time.Second, time.Millisecond)

	status, body := get(t, addr)
	assert.Equal(t, http.StatusOK, status, "a new connection within the delay is served")
	assert.Equal(t, "ok", body)

	require.Eventually(t, func() bool { return refused(t.Context(), addr) }, 5*time.Second, 10*time.Millisecond)
	assert.GreaterOrEqual(t, time.Since(stopped), delay, "connections are refused only once the delay has passed")
	require.NoError(t, waitFor(t, done))
}

func TestNoDrainDelayStopsAcceptingAtOnce(t *testing.T) {
	t.Parallel()

	s := listening(t, httpserver.Spec{Handler: ok})
	addr := s.Addr()

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	require.Eventually(t, func() bool { return s.Ready() == nil }, 5*time.Second, time.Millisecond)

	stopped := time.Now()

	cancel()

	require.NoError(t, waitFor(t, done))
	assert.Less(t, time.Since(stopped), 500*time.Millisecond)
	assert.True(t, refused(t.Context(), addr))
}

func TestListenerFailureEndsTheDrainDelay(t *testing.T) {
	t.Parallel()

	const delay = 2 * time.Second

	s := listening(t, httpserver.Spec{DrainDelay: delay, Handler: ok})

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	require.Eventually(t, func() bool { return s.Ready() == nil }, 5*time.Second, time.Millisecond)

	cancel()

	stopped := time.Now()

	require.Eventually(t, func() bool { return errors.Is(s.Ready(), httpserver.ErrDraining) },
		5*time.Second, time.Millisecond)

	time.Sleep(500 * time.Millisecond)
	require.NoError(t, httpserver.BreakListener(s))

	err := waitFor(t, done)
	require.ErrorIs(t, err, net.ErrClosed)
	assert.Less(t, time.Since(stopped), delay, "Serve didn't wait out the rest of the delay")
}

func TestShutdownTimeoutStartsAfterTheDrainDelay(t *testing.T) {
	t.Parallel()

	const (
		delay   = 300 * time.Millisecond
		timeout = 300 * time.Millisecond
	)

	entered := make(chan struct{}, 1)
	release := make(chan struct{})

	t.Cleanup(func() { close(release) })

	s := listening(
		t,
		httpserver.Spec{
			Config:     httpserver.Config{ShutdownTimeout: timeout},
			DrainDelay: delay,
			Handler:    blocking(entered, release),
		},
	)
	addr := s.Addr()

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	go func() { _, _, _ = fetch(t.Context(), addr) }()

	<-entered

	stopped := time.Now()

	cancel()

	err := waitFor(t, done)
	require.ErrorIs(t, err, httpserver.ErrShutdownTimeout)
	assert.GreaterOrEqual(t, time.Since(stopped), delay+timeout, "the delay and the timeout add up")
}

func TestADecorationPassesTheDrainDelayOn(t *testing.T) {
	t.Parallel()

	const delay = 300 * time.Millisecond

	var (
		built    atomic.Int32
		returned time.Time
	)

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain()},
			provideSettings("api", httpserver.Settings{DrainDelay: delay}),
			passOn(&built),
		),
		httpserver.ProvideRunner("api"),
		probe(func(ctx context.Context, s servers) error {
			_, _, err := fetch(ctx, s.API.Addr())
			returned = time.Now()

			return err
		}),
	)

	require.NoError(t, err)
	assert.Equal(t, int32(1), built.Load(), "the decoration built api")
	assert.GreaterOrEqual(t, time.Since(returned), delay, "api kept accepting for the delay once the app stopped")
}

func TestReadyBeforeServing(t *testing.T) {
	t.Parallel()

	s := build(t, httpserver.Spec{Config: httpserver.Config{Host: "127.0.0.1"}, Handler: ok}, nil)
	require.ErrorIs(t, s.Ready(), httpserver.ErrNotServing, "built")

	require.NoError(t, s.Listen(t.Context()))
	t.Cleanup(func() { _ = s.Close() })

	require.ErrorIs(t, s.Ready(), httpserver.ErrNotServing, "bound")
}

func TestReadyWhileServing(t *testing.T) {
	t.Parallel()

	s := listening(t, httpserver.Spec{Handler: ok})

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	status, _ := get(t, s.Addr())
	require.Equal(t, http.StatusOK, status)
	require.NoError(t, s.Ready())

	cancel()
	require.NoError(t, waitFor(t, done))
	require.ErrorIs(t, s.Ready(), httpserver.ErrNotServing, "once drained")
}

func TestReadyThroughTheDrain(t *testing.T) {
	t.Parallel()

	const delay = 300 * time.Millisecond

	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })

	t.Cleanup(releaseOnce)

	s := listening(
		t,
		httpserver.Spec{
			Config:     httpserver.Config{ShutdownTimeout: 5 * time.Second},
			DrainDelay: delay,
			Handler:    blocking(entered, release),
		},
	)
	addr := s.Addr()

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)
	results := make(chan error, 2)

	go func() {
		_, _, err := fetch(t.Context(), addr)

		results <- err
	}()

	waitEntered(t, entered)
	cancel()

	require.Eventually(t, func() bool { return errors.Is(s.Ready(), httpserver.ErrDraining) },
		5*time.Second, time.Millisecond, "within the delay")

	go func() {
		_, _, err := fetch(t.Context(), addr)

		results <- err
	}()

	waitEntered(t, entered)

	require.Eventually(t, func() bool { return refused(t.Context(), addr) }, 5*time.Second, 10*time.Millisecond)
	require.ErrorIs(t, s.Ready(), httpserver.ErrDraining, "while requests drain")

	releaseOnce()

	require.NoError(t, waitFor(t, results))
	require.NoError(t, waitFor(t, results))
	require.NoError(t, waitFor(t, done))
	require.ErrorIs(t, s.Ready(), httpserver.ErrNotServing, "once drained")
}

func TestReadyAfterAListenerFailure(t *testing.T) {
	t.Parallel()

	s := listening(t, httpserver.Spec{Handler: ok})
	done := serving(t.Context(), s)

	require.Eventually(t, func() bool { return s.Ready() == nil }, 5*time.Second, time.Millisecond)
	require.NoError(t, httpserver.BreakListener(s))
	require.Error(t, waitFor(t, done))
	require.ErrorIs(t, s.Ready(), httpserver.ErrNotServing)
}

// isDone reports whether s has signalled it's done.
func isDone(s *httpserver.Server) bool {
	select {
	case <-s.Done():
		return true
	default:
		return false
	}
}

func TestDoneAfterADrain(t *testing.T) {
	t.Parallel()

	s := listening(t, httpserver.Spec{Handler: ok})

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	status, _ := get(t, s.Addr())
	require.Equal(t, http.StatusOK, status)
	require.False(t, isDone(s), "not done while serving")

	watchers := make(chan struct{}, 3)

	for range cap(watchers) {
		go func() {
			<-s.Done()

			watchers <- struct{}{}
		}()
	}

	cancel()
	require.NoError(t, waitFor(t, done))
	assert.True(t, isDone(s), "done once Serve has returned")

	for range cap(watchers) {
		select {
		case <-watchers:
		case <-time.After(5 * time.Second):
			require.FailNow(t, "a watcher wasn't signalled")
		}
	}

	assert.True(t, isDone(s), "stays done")
}

func TestDoneAfterCloseOfAnUnservedListener(t *testing.T) {
	t.Parallel()

	s := listening(t, httpserver.Spec{Handler: ok})
	require.False(t, isDone(s))

	require.NoError(t, s.Close())
	assert.True(t, isDone(s))
}

func TestNotDoneWithinTheDrainDelay(t *testing.T) {
	t.Parallel()

	s := listening(t, httpserver.Spec{DrainDelay: 500 * time.Millisecond, Handler: ok})

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	require.Eventually(t, func() bool { return s.Ready() == nil }, 5*time.Second, time.Millisecond)

	cancel()

	require.Eventually(t, func() bool { return errors.Is(s.Ready(), httpserver.ErrDraining) },
		5*time.Second, time.Millisecond)
	assert.False(t, isDone(s))

	require.NoError(t, waitFor(t, done))
	assert.True(t, isDone(s))
}

func TestNotDoneWhenNeverBound(t *testing.T) {
	t.Parallel()

	s := build(t, httpserver.Spec{Config: httpserver.Config{Host: "127.0.0.1"}, Handler: ok}, nil)

	require.NoError(t, s.Close())
	assert.False(t, isDone(s))
}

// waitEntered waits for a blocking handler to signal a request arrived, failing the test if none does within a few
// seconds.
func waitEntered(t *testing.T, entered <-chan struct{}) {
	t.Helper()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for a request to arrive")
	}
}

func TestLogsDrainingWhenTheContextEnds(t *testing.T) {
	t.Parallel()

	const delay = 2 * time.Second

	rec := newRecorder()
	s := build(
		t,
		httpserver.Spec{Config: httpserver.Config{Host: "127.0.0.1"}, DrainDelay: delay, Handler: ok},
		slog.New(rec),
	)

	require.NoError(t, s.Listen(t.Context()))
	t.Cleanup(func() { _ = s.Close() })

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	require.Eventually(t, func() bool { return s.Ready() == nil }, 5*time.Second, time.Millisecond)

	stopped := time.Now()

	cancel()

	require.Eventually(t, func() bool {
		_, found := rec.find("http server draining")

		return found
	}, delay/2, time.Millisecond, "logged at the start of the delay, not after it")
	assert.Less(t, time.Since(stopped), delay)

	draining, _ := rec.find("http server draining")
	assert.Equal(t, slog.LevelInfo, draining.Level)
	assert.Equal(t, "2s", draining.Attrs["drain_delay"])

	require.NoError(t, waitFor(t, done))
}

func TestHandlerIncludesTheTelemetry(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	s, err := httpserver.NewProvider(
		httpserver.ProviderParams{TracerProvider: rec.tp},
	)(
		httpserver.Spec{Config: plain(), Handler: ok},
	)
	require.NoError(t, err)

	s.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	spans := rec.spans.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, trace.SpanKindServer, spans[0].SpanKind())
}

func TestHandlerWithoutTelemetryIsTheGivenHandler(t *testing.T) {
	t.Parallel()

	h := &capture{}
	s, err := httpserver.NewProvider(httpserver.ProviderParams{})(httpserver.Spec{Config: plain(), Handler: h})
	require.NoError(t, err)

	assert.Same(t, h, s.Handler())
}

func TestHandlerCarriesNoResolver(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	cfg := plain()
	cfg.TrustedProxies = clientip.TrustedProxies{Private: true}

	s, err := httpserver.NewProvider(
		httpserver.ProviderParams{TracerProvider: rec.tp},
	)(
		httpserver.Spec{Config: cfg, Handler: ok},
	)
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	req.RemoteAddr = "10.1.2.3:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.7")

	s.Handler().ServeHTTP(httptest.NewRecorder(), req)

	spans := rec.spans.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, "10.1.2.3", spanClientAddress(spans[0]))
}

func TestHandlerCarriesNoShutdownSignal(t *testing.T) {
	t.Parallel()

	var signal <-chan struct{} = make(chan struct{})

	s, err := httpserver.NewProvider(
		httpserver.ProviderParams{},
	)(
		httpserver.Spec{Config: plain(), Handler: http.HandlerFunc(
			func(_ http.ResponseWriter, r *http.Request) {
				signal = httpserver.ShuttingDown(r.Context())
			},
		)},
	)
	require.NoError(t, err)

	s.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	assert.Nil(t, signal, "a nil channel, which never closes")
}

// fired reports whether signal has closed.
func fired(signal <-chan struct{}) bool {
	select {
	case <-signal:
		return true
	default:
		return false
	}
}

func TestRequestsSeeTheirServerShutDown(t *testing.T) {
	t.Parallel()

	const delay = 200 * time.Millisecond

	signals := make(chan (<-chan struct{}), 1)
	firedAt := make(chan time.Time, 1)

	s := listening(
		t,
		httpserver.Spec{
			Config:     httpserver.Config{ShutdownTimeout: 5 * time.Second},
			DrainDelay: delay,
			Handler: http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					signal := httpserver.ShuttingDown(r.Context())

					signals <- signal

					<-signal

					firedAt <- time.Now()

					_, _ = io.WriteString(w, "done")
				},
			),
		},
	)

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	type result struct {
		status int
		body   string
		err    error
	}

	results := make(chan result, 1)

	go func() {
		status, body, err := fetch(t.Context(), s.Addr())

		results <- result{status, body, err}
	}()

	var signal <-chan struct{}

	select {
	case signal = <-signals:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for a request to arrive")
	}

	require.NotNil(t, signal)
	assert.False(t, fired(signal), "not fired while the server's context is live")

	stopped := time.Now()

	cancel()

	select {
	case at := <-firedAt:
		elapsed := at.Sub(stopped)

		assert.GreaterOrEqual(t, elapsed, delay, "not fired within the drain delay")
		assert.Less(t, elapsed, delay+time.Second, "fired once the drain delay passed")
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the shutdown signal never fired")
	}

	assert.Equal(t, result{http.StatusOK, "done", nil}, <-results, "the request still finished and responded")
	require.NoError(t, waitFor(t, done))
}

func TestNoShutdownSignalOutsideAServer(t *testing.T) {
	t.Parallel()

	assert.Nil(t, httpserver.ShuttingDown(t.Context()))
}
