package grpcserver_test

//go:generate sh -c "cd testdata && buf generate && mv gen/acme/v1/services.pb.go ../services_test.go && mv gen/acme/v1/services.connect.go ../services_connect_test.go && rm -r gen"

import (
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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/grpc/grpcserver"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// sites is a SitesServiceHandler running the functions it's given. Get echoes the name it's sent when it has no
// function; Watch and Sync answer Unimplemented.
type sites struct {
	UnimplementedSitesServiceHandler

	get   func(ctx context.Context, req *GetRequest) (*GetResponse, error)
	watch func(ctx context.Context, req *WatchRequest, stream SitesServiceWatchServerStream) error
	sync  func(ctx context.Context, stream SitesServiceSyncServerStream) error
}

func (s *sites) Get(ctx context.Context, req *GetRequest) (*GetResponse, error) {
	if s.get == nil {
		return &GetResponse{Name: req.GetName()}, nil
	}

	return s.get(ctx, req)
}

func (s *sites) Watch(ctx context.Context, req *WatchRequest, stream SitesServiceWatchServerStream) error {
	if s.watch == nil {
		return s.UnimplementedSitesServiceHandler.Watch(ctx, req, stream)
	}

	return s.watch(ctx, req, stream)
}

func (s *sites) Sync(ctx context.Context, stream SitesServiceSyncServerStream) error {
	if s.sync == nil {
		return s.UnimplementedSitesServiceHandler.Sync(ctx, stream)
	}

	return s.sync(ctx, stream)
}

// Register registers s as acme.v1.SitesService.
func (s *sites) Register(srv *connect.Server) {
	RegisterSitesServiceHandler(srv, s)
}

// users is a UsersServiceHandler whose Lookup answers "user " and the name it's sent.
type users struct {
	UnimplementedUsersServiceHandler
}

func (users) Lookup(_ context.Context, req *LookupRequest) (*LookupResponse, error) {
	return &LookupResponse{Name: "user " + req.GetName()}, nil
}

// Register registers u as acme.v1.UsersService.
func (u users) Register(srv *connect.Server) {
	RegisterUsersServiceHandler(srv, u)
}

// plain returns a Spec for a plaintext server on 127.0.0.1:0, with default settings.
func plain() grpcserver.Spec {
	return grpcserver.Spec{
		Config: grpcserver.Config{Config: httpserver.Config{Host: "127.0.0.1", ShutdownTimeout: time.Second}},
	}
}

// servers is what a test injects to reach the named servers, as an app would.
type servers struct {
	fx.In

	GRPC  *httpserver.Server `name:"httpserver:server:grpc"  optional:"true"`
	Admin *httpserver.Server `name:"httpserver:server:admin" optional:"true"`
}

// modules returns httpserver's and grpcserver's Modules and a logger that discards, as every test app lists them.
func modules() fx.Option {
	return fx.Options(httpserver.Module, grpcserver.Module, fx.Supply(slog.New(slog.DiscardHandler)))
}

// started starts an app of opts under fxtest, stopping it at the end of the test, and returns the servers it built.
func started(t *testing.T, opts ...fx.Option) servers {
	t.Helper()

	var got servers

	app := fxtest.New(t, modules(), fx.Options(opts...), fx.Invoke(func(s servers) { got = s }))
	app.RequireStart()

	t.Cleanup(app.RequireStop)

	return got
}

// serving binds s, an injected server, and serves it until the test ends.
func serving(t *testing.T, s *httpserver.Server) *running {
	t.Helper()

	require.NoError(t, s.Listen(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	r := &running{server: s, stop: cancel, done: done}

	go func() {
		defer close(done)

		r.err = s.Serve(ctx)
	}()

	t.Cleanup(func() {
		cancel()
		<-done
	})

	return r
}

// running is a gRPC server serving on 127.0.0.1 until stop ends its serve context, as its runner's would.
type running struct {
	server *httpserver.Server
	stop   context.CancelFunc
	done   <-chan struct{}
	err    error
}

// addr returns the address the server is bound to.
func (r *running) addr() string {
	return r.server.Addr().String()
}

// shutdown ends the server's serve context and returns what Serve returned.
func (r *running) shutdown(t *testing.T) error {
	t.Helper()

	r.stop()

	return r.wait(t)
}

// wait returns what Serve returned, failing the test if it doesn't return within a few seconds.
func (r *running) wait(t *testing.T) error {
	t.Helper()

	waitFor(t, r.done)

	return r.err
}

// params is how a test builds a server: the logger and telemetry httpserver's Provider takes, the logger grpcserver's
// Provider takes too, and the httpserver middleware around the server.
type params struct {
	server     httpserver.ProviderParams
	middleware []httpserver.Middleware
}

// serve builds a gRPC server for spec and services through grpcserver's Provider with opts, wraps it in an httpserver
// server built from the spec's httpserver Config and Settings with unencrypted HTTP/2, binds it and serves it until the
// test ends.
func serve(t *testing.T, spec grpcserver.Spec, services []grpcserver.Service, opts ...grpcserver.Option) *running {
	t.Helper()

	return serveWith(t, params{}, spec, services, opts...)
}

// serveWith is serve with the httpserver Provider's params and the middleware in p.
func serveWith(
	t *testing.T,
	p params,
	spec grpcserver.Spec,
	services []grpcserver.Service,
	opts ...grpcserver.Option,
) *running {
	t.Helper()

	h, err := grpcserver.NewProvider(grpcserver.ProviderParams{Logger: p.server.Logger})(spec, services, opts...)
	require.NoError(t, err)

	s, err := httpserver.NewProvider(p.server)(httpSpec(spec, httpserver.Chain(h, p.middleware...)))
	require.NoError(t, err)

	require.NoError(t, s.Listen(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	r := &running{server: s, stop: cancel, done: done}

	go func() {
		defer close(done)

		r.err = s.Serve(ctx)
	}()

	t.Cleanup(func() {
		cancel()
		<-done
	})

	return r
}

// httpSpec returns the httpserver spec serving h from spec's httpserver Config and Settings, with unencrypted HTTP/2,
// as ProvideServer builds it.
func httpSpec(spec grpcserver.Spec, h http.Handler) httpserver.Spec {
	settings := spec.Settings.Settings
	settings.UnencryptedHTTP2 = true

	return httpserver.Spec{Config: spec.Config.Config, Settings: settings, Handler: h}
}

// dial returns a grpc-go client of the server at addr over creds, closed at the end of the test.
func dial(t *testing.T, addr string, creds credentials.TransportCredentials) *grpc.ClientConn {
	t.Helper()

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(creds))
	require.NoError(t, err)

	t.Cleanup(func() { _ = conn.Close() })

	return conn
}

// h2c returns a grpc-go client of r without TLS, speaking HTTP/2 with prior knowledge.
func h2c(t *testing.T, r *running) *grpc.ClientConn {
	t.Helper()

	return dial(t, r.addr(), insecure.NewCredentials())
}

// get calls acme.v1.SitesService/Get on conn with name.
func get(ctx context.Context, conn *grpc.ClientConn, name string) (*GetResponse, error) {
	var res GetResponse

	if err := conn.Invoke(ctx, SitesServiceGetProcedure, &GetRequest{Name: name}, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// watch opens acme.v1.SitesService/Watch on conn and returns its stream once the request is sent.
func watch(ctx context.Context, conn *grpc.ClientConn) (grpc.ClientStream, error) {
	stream, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, SitesServiceWatchProcedure)
	if err != nil {
		return nil, err
	}

	if sendErr := stream.SendMsg(&WatchRequest{Name: "acme"}); sendErr != nil {
		return nil, sendErr
	}

	return stream, stream.CloseSend()
}

// vanish opens acme.v1.SitesService/Sync on r with timeout as its Grpc-Timeout, then does nothing more: it never sends,
// reads or resets the stream, as a client the network has cut off, whose connection stays open.
func vanish(t *testing.T, r *running, timeout string) {
	t.Helper()

	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)

	transport := &http.Transport{Protocols: protocols}
	body, w := io.Pipe()

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://"+r.addr()+SitesServiceSyncProcedure,
		body,
	)
	require.NoError(t, err)

	req.Header.Set("Content-Type", "application/grpc+proto")
	req.Header.Set("TE", "trailers")
	req.Header.Set("Grpc-Timeout", timeout)

	done := make(chan struct{})

	go func() {
		defer close(done)

		if res, tripErr := transport.RoundTrip(req); tripErr == nil {
			<-t.Context().Done()

			_ = res.Body.Close()
		}
	}()

	t.Cleanup(func() {
		_ = w.Close()

		<-done

		transport.CloseIdleConnections()
	})
}

// blockers are the ways a streaming handler blocks on a client that has gone, without watching its context.
var blockers = map[string]func(stream SitesServiceSyncServerStream) error{
	"receiving": func(stream SitesServiceSyncServerStream) error {
		_, err := stream.Receive()

		return err
	},
	"sending": func(stream SitesServiceSyncServerStream) error {
		for {
			if err := stream.Send(&SyncResponse{Text: strings.Repeat("a", 1<<20)}); err != nil {
				return err
			}
		}
	},
}

// syncing is a Sync handler that runs block, sending its context to entered as it starts and its error to returned as
// it ends.
func syncing(
	block func(SitesServiceSyncServerStream) error,
	entered chan<- context.Context,
	returned chan<- error,
) *sites {
	return &sites{sync: func(ctx context.Context, stream SitesServiceSyncServerStream) error {
		entered <- ctx

		err := block(stream)

		returned <- err

		return err
	}}
}

// receiveAll reads stream's messages until it ends, returning their sequences and the error it ended with, nil for
// a clean end.
func receiveAll(stream grpc.ClientStream) ([]int32, error) {
	var got []int32

	for {
		var res WatchResponse

		err := stream.RecvMsg(&res)

		switch {
		case errors.Is(err, io.EOF):
			return got, nil
		case err != nil:
			return got, err
		}

		got = append(got, res.GetSequence())
	}
}

// codeOf returns the gRPC code and message a grpc-go call failed with.
func codeOf(t *testing.T, err error) (codes.Code, string) {
	t.Helper()

	s, ok := status.FromError(err)
	require.True(t, ok, "not a gRPC status: %v", err)

	return s.Code(), s.Message()
}

// connectClient returns a Connect client of r speaking the Connect protocol over HTTP/1.1.
func connectClient(r *running) SitesServiceClient {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)

	transport := connecthttp.NewTransport(
		&http.Client{Transport: &http.Transport{Protocols: protocols}},
		"http://"+r.addr(),
	)

	return NewSitesServiceClient(connect.NewClient(transport))
}

// waitFor returns what done receives, failing the test if nothing arrives within a few seconds.
func waitFor[T any](t *testing.T, done <-chan T) T {
	t.Helper()

	select {
	case v := <-done:
		return v
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting")

		var zero T

		return zero
	}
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

// atError returns every record at Error handed to the recorder so far.
func (r *recorder) atError() []record {
	return slices.DeleteFunc(r.all(), func(rec record) bool { return rec.Level != slog.LevelError })
}

// authority is a private CA for TLS tests.
type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pool *x509.CertPool
}

// newAuthority returns a self-signed CA.
func newAuthority(t *testing.T) authority {
	t.Helper()

	key := newKey(t)
	tmpl := &x509.Certificate{
		SerialNumber:          serial(t),
		Subject:               pkix.Name{CommonName: "grpcserver test CA"},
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

// serverTLS writes a server key pair for 127.0.0.1, issued by a, into dir and returns the TLS section serving it.
func (a authority) serverTLS(t *testing.T, dir string) tlsconfig.ServerConfig {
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

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	certFile := filepath.Join(dir, "server.crt")
	keyFile := filepath.Join(dir, "server.key")

	require.NoError(t, os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))
	require.NoError(t, os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600))

	return tlsconfig.ServerConfig{Enabled: true, Cert: fileURI(certFile), Key: fileURI(keyFile)}
}

// clientTLS returns client credentials trusting only a.
func (a authority) clientTLS() credentials.TransportCredentials {
	return credentials.NewTLS(&tls.Config{RootCAs: a.pool, MinVersion: tls.VersionTLS12})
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

// fileURI returns a TLS setting backed by path as a file: URI, as an operator would give it. path must be absolute.
func fileURI(path string) configvalue.Bytes {
	var v configvalue.Bytes

	if err := v.UnmarshalText([]byte("file://" + path)); err != nil {
		panic(err)
	}

	return v
}
