package httpserver_test

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
	"go.saifmahmud.name/pkg/kernelrun"
)

// authority is a private CA for TLS tests.
type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pool *x509.CertPool
}

// keyPair is a server certificate an authority issued, written as PEM to CertFile and KeyFile.
type keyPair struct {
	CertFile string
	KeyFile  string
	Cert     *x509.Certificate
}

// newAuthority returns a self-signed CA.
func newAuthority(t *testing.T) authority {
	t.Helper()

	key := newKey(t)
	tmpl := &x509.Certificate{
		SerialNumber:          serial(t),
		Subject:               pkix.Name{CommonName: "httpserver test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)

	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)

	pool := x509.NewCertPool()
	pool.AddCert(cert)

	return authority{cert: cert, key: key, pool: pool}
}

// issue writes a server key pair, valid for 127.0.0.1, into dir as server.crt and server.key.
func (a authority) issue(t *testing.T, dir string) keyPair {
	t.Helper()

	key := newKey(t)
	tmpl := &x509.Certificate{
		SerialNumber: serial(t),
		Subject:      pkix.Name{CommonName: "server"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.cert, &key.PublicKey, a.key)
	require.NoError(t, err)

	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	pair := keyPair{
		CertFile: filepath.Join(dir, "server.crt"),
		KeyFile:  filepath.Join(dir, "server.key"),
		Cert:     cert,
	}

	writePEM(t, pair.CertFile, "CERTIFICATE", der)
	writePEM(t, pair.KeyFile, "PRIVATE KEY", keyDER)

	return pair
}

// clientConfig returns a client TLS configuration trusting only the authority and offering protos through ALPN.
func (a authority) clientConfig(protos ...string) *tls.Config {
	return &tls.Config{RootCAs: a.pool, NextProtos: protos, MinVersion: tls.VersionTLS12}
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	return key
}

func serial(t *testing.T) *big.Int {
	t.Helper()

	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	require.NoError(t, err)

	return n
}

func writePEM(t *testing.T, path, blockType string, der []byte) {
	t.Helper()

	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}), 0o600))
}

// recorder is a slog handler that keeps every record it's handed, at every level, with the attributes added through
// WithAttrs.
type recorder struct {
	mu      *sync.Mutex
	records *[]record
	attrs   []slog.Attr
}

// record is a record a recorder was handed, with each attribute's value as a string.
type record struct {
	Level   slog.Level
	Message string
	Attrs   map[string]string
}

func newRecorder() *recorder {
	return &recorder{mu: &sync.Mutex{}, records: &[]record{}}
}

func (*recorder) Enabled(context.Context, slog.Level) bool {
	return true
}

func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	attrs := make(map[string]string)

	for _, a := range r.attrs {
		attrs[a.Key] = a.Value.String()
	}

	rec.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.String()

		return true
	})

	r.mu.Lock()
	defer r.mu.Unlock()

	*r.records = append(*r.records, record{Level: rec.Level, Message: rec.Message, Attrs: attrs})

	return nil
}

func (r *recorder) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &recorder{mu: r.mu, records: r.records, attrs: slices.Concat(r.attrs, attrs)}
}

func (r *recorder) WithGroup(string) slog.Handler {
	return r
}

// all returns every record handed to the recorder, or any handler derived from it, so far.
func (r *recorder) all() []record {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(*r.records)
}

// find returns the first record with message, and whether there is one.
func (r *recorder) find(message string) (record, bool) {
	for _, rec := range r.all() {
		if rec.Message == message {
			return rec, true
		}
	}

	return record{}, false
}

// ok is a handler that answers "ok".
var ok = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	_, _ = io.WriteString(w, "ok")
})

// answerClientIP is a handler that answers with the request's client IP.
var answerClientIP = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	_, _ = io.WriteString(w, clientip.FromRequest(r))
})

// answerProto is a handler that answers with the protocol the request was served over.
var answerProto = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	_, _ = io.WriteString(w, r.Proto)
})

// priorKnowledge returns a client that speaks only HTTP/2 over plaintext, with prior knowledge: it opens every
// connection with the HTTP/2 preface, as gRPC clients do without TLS.
func priorKnowledge() *http.Client {
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)

	return &http.Client{Transport: &http.Transport{Protocols: protocols}}
}

// protoOf requests / from the server at addr over plaintext with client, from a server answering with answerProto,
// and returns the protocol the request was served over. It asserts nothing, so a runner's goroutine can call it, and
// closes the client's connections before it returns.
func protoOf(ctx context.Context, client *http.Client, addr net.Addr) (string, error) {
	defer client.CloseIdleConnections()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr.String()+"/", nil)
	if err != nil {
		return "", err
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)

	return string(body), err
}

// http2Preface is the connection preface an HTTP/2 client sends first.
const http2Preface = "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"

// answersPrefaceOverHTTP1 sends the HTTP/2 connection preface to the server at addr over plaintext and reports whether
// the server answered with an HTTP/1.1 response, rather than with HTTP/2 frames.
func answersPrefaceOverHTTP1(t *testing.T, addr net.Addr) bool {
	t.Helper()

	var d net.Dialer

	conn, err := d.DialContext(t.Context(), "tcp", addr.String())
	require.NoError(t, err)

	defer conn.Close()

	_, err = io.WriteString(conn, http2Preface)
	require.NoError(t, err)

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))

	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return false
	}

	_ = resp.Body.Close()

	return resp.ProtoMajor == 1
}

// through serves a request from remoteAddr, carrying xff (one X-Forwarded-For line per element), with the base context
// and handler of the net/http server s.Serve would run, and returns the response body. A real listener always reports
// 127.0.0.1, so this is how a test reaches s with any remote address.
func through(t *testing.T, s *httpserver.Server, remoteAddr string, xff ...string) string {
	t.Helper()

	srv := httpserver.HTTPServer(t.Context(), s)

	req := httptest.NewRequestWithContext(srv.BaseContext(nil), http.MethodGet, "/", nil)
	req.RemoteAddr = remoteAddr

	for _, line := range xff {
		req.Header.Add("X-Forwarded-For", line)
	}

	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)

	return rec.Body.String()
}

// build builds a server for spec through a Provider logging to logger, with opts.
func build(t *testing.T, spec httpserver.Spec, logger *slog.Logger, opts ...httpserver.Option) *httpserver.Server {
	t.Helper()

	s, err := httpserver.NewProvider(httpserver.ProviderParams{Logger: logger})(spec, opts...)
	require.NoError(t, err)

	return s
}

// listening builds a plaintext server for spec, on 127.0.0.1 unless its Config sets a host, and binds it, closing it at
// the end of the test.
func listening(t *testing.T, spec httpserver.Spec) *httpserver.Server {
	t.Helper()

	if spec.Config.Host == "" {
		spec.Config.Host = "127.0.0.1"
	}

	s := build(t, spec, slog.New(slog.DiscardHandler))

	require.NoError(t, s.Listen(t.Context()))
	t.Cleanup(func() { _ = s.Close() })

	return s
}

// hostPort returns a Config listening on addr's host and port.
func hostPort(t *testing.T, addr net.Addr) httpserver.Config {
	t.Helper()

	tcp, isTCP := addr.(*net.TCPAddr)
	require.True(t, isTCP)

	return httpserver.Config{Host: tcp.IP.String(), Port: tcp.Port}
}

// serving runs s.Serve on ctx in a goroutine and returns a channel that receives its result.
func serving(ctx context.Context, s *httpserver.Server) <-chan error {
	done := make(chan error, 1)

	go func() { done <- s.Serve(ctx) }()

	return done
}

// get requests / from the server at addr over plaintext and returns the status code and body.
func get(t *testing.T, addr net.Addr) (int, string) {
	t.Helper()

	status, body, err := fetch(t.Context(), addr)
	require.NoError(t, err)

	return status, body
}

// fetch requests / from the server at addr over plaintext and returns the status code and body. It asserts nothing,
// so goroutines other than the test's, such as kernelrun's runners, can call it.
func fetch(ctx context.Context, addr net.Addr) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr.String()+"/", nil)
	if err != nil {
		return 0, "", err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)

	return resp.StatusCode, string(body), err
}

// refused reports whether a new connection to addr is refused. It sets no timeout: on a busy machine a dial can be slow
// while the server still accepts, and that isn't a refusal.
func refused(ctx context.Context, addr net.Addr) bool {
	var d net.Dialer

	conn, err := d.DialContext(ctx, "tcp", addr.String())
	if err != nil {
		return errors.Is(err, syscall.ECONNREFUSED)
	}

	_ = conn.Close()

	return false
}

// waitFor returns what done receives, failing the test if nothing arrives within a few seconds.
func waitFor(t *testing.T, done <-chan error) error {
	t.Helper()

	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting")

		return nil
	}
}

// configs holds each test server's Config by name, supplied whole so constructors can pick their own.
type configs map[string]httpserver.Config

// servers is what a test runner injects to reach the named servers, as an app would.
type servers struct {
	fx.In

	API   *httpserver.Server `name:"httpserver:server:api"   optional:"true"`
	Admin *httpserver.Server `name:"httpserver:server:admin" optional:"true"`
}

// plain returns a Config for a plaintext server on 127.0.0.1:0.
func plain() httpserver.Config {
	return httpserver.Config{Host: "127.0.0.1", ShutdownTimeout: time.Second}
}

// provide provides the server name, answering with its own name, and counts its constructor's calls in calls.
func provide(name string, calls *atomic.Int32) fx.Option {
	return httpserver.ProvideServer(name, func(c configs) httpserver.Spec {
		calls.Add(1)

		return httpserver.Spec{Config: c[name], Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, name)
		})}
	})
}

// provideSettings provides the server name, answering with its own name, built from its Config in configs and
// settings.
func provideSettings(name string, settings httpserver.Settings) fx.Option {
	return httpserver.ProvideServer(name, func(c configs) httpserver.Spec {
		return httpserver.Spec{Config: c[name], Settings: settings, Handler: http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, name)
			},
		)}
	})
}

// passOn decorates the Provider to pass each server's spec on unchanged, counting the servers it builds in built.
func passOn(built *atomic.Int32) fx.Option {
	return fx.Decorate(func(p httpserver.Provider) httpserver.Provider {
		return func(spec httpserver.Spec, opts ...httpserver.Option) (*httpserver.Server, error) {
			built.Add(1)

			return p(spec, opts...)
		}
	})
}

// shared returns the options every command of a test app lists: the Module, a logger and the configs.
func shared(logger *slog.Logger, c configs, opts ...fx.Option) fx.Option {
	return fx.Options(append([]fx.Option{httpserver.Module, fx.Supply(logger, c)}, opts...)...)
}

// run runs an app of opts under kernelrun.
func run(t *testing.T, opts ...fx.Option) error {
	t.Helper()

	return kernelrun.Run(t.Context(), kernelrun.Options{StopTimeout: 5 * time.Second}, opts...)
}

// probe registers a runner that calls f with the servers once the app has started, and returns f's result.
func probe(f func(ctx context.Context, s servers) error) fx.Option {
	return kernelrun.ProvideRunner("probe", func(s servers) kernelrun.Func {
		return func(ctx context.Context) error { return f(ctx, s) }
	})
}

// idle registers a runner that returns at once, for commands that run nothing else.
var idle = kernelrun.WithRunner("idle", func(context.Context) error { return nil })

// fileURI returns a TLS setting backed by path as a file: URI, as an operator would give it. path must be absolute.
func fileURI(path string) configvalue.Bytes {
	var v configvalue.Bytes

	if err := v.UnmarshalText([]byte("file://" + path)); err != nil {
		panic(err)
	}

	return v
}

// spanClientAddress returns the client.address the span recorded, or "" when it has none.
func spanClientAddress(span sdktrace.ReadOnlySpan) string {
	for _, a := range span.Attributes() {
		if a.Key == semconv.ClientAddressKey {
			return a.Value.AsString()
		}
	}

	return ""
}
