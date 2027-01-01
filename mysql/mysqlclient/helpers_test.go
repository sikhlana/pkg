package mysqlclient_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/mysql/mysqlclient"
)

// build builds a pool for cfg, with the default settings, through p, with opts, and closes it at the end of the test.
func build(t *testing.T, p mysqlclient.ProviderParams, cfg mysqlclient.Config, opts ...mysqlclient.Option) *sql.DB {
	t.Helper()

	return buildSpec(t, p, mysqlclient.Spec{Config: cfg}, opts...)
}

// buildSpec builds a pool for spec through p, with opts, and closes it at the end of the test.
func buildSpec(t *testing.T, p mysqlclient.ProviderParams, spec mysqlclient.Spec, opts ...mysqlclient.Option) *sql.DB {
	t.Helper()

	db, err := mysqlclient.NewProvider(p)(spec, opts...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	return db
}

// configKeys returns every key t's fields decode from, as configvalidator names them, beneath prefix.
func configKeys(t reflect.Type, prefix string) []string {
	var keys []string

	for f := range t.Fields() {
		segment, ok := configvalidator.KeySegment(f)

		if !ok {
			continue
		}

		key := prefix

		if segment != "" {
			key = strings.TrimPrefix(prefix+"."+segment, ".")
		}

		if f.Type.Kind() == reflect.Struct && !configvalidator.DecodesText(f.Type) {
			keys = append(keys, configKeys(f.Type, key)...)

			continue
		}

		keys = append(keys, key)
	}

	return keys
}

// fileURI returns a value backed by path as a file: URI, as an operator would give it. path must be absolute.
func fileURI[T any](path string) configvalue.Value[T] {
	var v configvalue.Value[T]

	if err := v.UnmarshalText([]byte("file://" + path)); err != nil {
		panic(err)
	}

	return v
}

// writeFile writes contents to a file named name in dir, replacing it, and returns its path.
func writeFile(t *testing.T, dir, name, contents string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))

	return path
}

// closedPort returns a port on 127.0.0.1 that nothing listens on.
func closedPort(t *testing.T) int {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	_, port, err := net.SplitHostPort(l.Addr().String())
	require.NoError(t, err)
	require.NoError(t, l.Close())

	n, err := strconv.Atoi(port)
	require.NoError(t, err)

	return n
}

// proxy stands between a pool and a server, and can leave new connections unanswered, as a wedged server or the load
// balancer in front of one does.
type proxy struct {
	server     server
	port       int
	silent     atomic.Bool  // leaves the connections it accepts unanswered
	unanswered atomic.Int32 // connections accepted while silent

	mu    sync.Mutex
	conns []net.Conn
}

// newProxy starts a proxy to srv on 127.0.0.1, closed at the end of the test.
func newProxy(t *testing.T, srv server) *proxy {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	addr, err := netip.ParseAddrPort(l.Addr().String())
	require.NoError(t, err)

	p := &proxy{server: srv, port: int(addr.Port())}

	go func() {
		for {
			client, acceptErr := l.Accept()
			if acceptErr != nil {
				return
			}

			p.serve(client)
		}
	}()

	t.Cleanup(func() {
		_ = l.Close()

		p.drop()
	})

	return p
}

// serve keeps client open without a word while the proxy is silent, and forwards it to the server otherwise.
func (p *proxy) serve(client net.Conn) {
	p.track(client)

	if p.silent.Load() {
		p.unanswered.Add(1)

		return
	}

	upstream, err := net.Dial("tcp", net.JoinHostPort(p.server.host, strconv.Itoa(p.server.port)))
	if err != nil {
		_ = client.Close()

		return
	}

	p.track(upstream)

	for dst, src := range map[net.Conn]net.Conn{client: upstream, upstream: client} {
		go func() {
			_, _ = io.Copy(dst, src)
			_ = dst.Close()
		}()
	}
}

func (p *proxy) track(c net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.conns = append(p.conns, c)
}

// drop closes every connection through the proxy.
func (p *proxy) drop() {
	p.mu.Lock()
	defer p.mu.Unlock()

	for _, c := range p.conns {
		_ = c.Close()
	}

	p.conns = nil
}

// keys returns the config key of every *configvalidator.Error joined in err.
func keys(t *testing.T, err error) []string {
	t.Helper()

	errs, found := errors.AsType[configvalidator.Errors](err)
	require.True(t, found)

	var got []string

	for _, e := range errs {
		violation, isViolation := errors.AsType[*configvalidator.Error](e)
		require.True(t, isViolation)

		got = append(got, violation.Key)
	}

	return got
}

// telemetryRecorder holds a tracer provider and a meter provider that keep what they record.
type telemetryRecorder struct {
	spans  *tracetest.SpanRecorder
	tp     *sdktrace.TracerProvider
	reader *sdkmetric.ManualReader
	mp     *sdkmetric.MeterProvider
}

func newTelemetryRecorder(t *testing.T) telemetryRecorder {
	t.Helper()

	spans := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()
	r := telemetryRecorder{
		spans:  spans,
		tp:     sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)),
		reader: reader,
		mp:     sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
	}

	t.Cleanup(func() {
		_ = r.tp.Shutdown(t.Context())
		_ = r.mp.Shutdown(t.Context())
	})

	return r
}

// collect returns every metric recorded so far, by name.
func (r telemetryRecorder) collect(t *testing.T) map[string]metricdata.Metrics {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, r.reader.Collect(t.Context(), &rm))

	got := make(map[string]metricdata.Metrics)

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			got[m.Name] = m
		}
	}

	return got
}

// points returns the int64 data points of m whose attributes include attr.
func points(m metricdata.Metrics, attr attribute.KeyValue) []metricdata.DataPoint[int64] {
	var all, got []metricdata.DataPoint[int64]

	switch data := m.Data.(type) {
	case metricdata.Sum[int64]:
		all = data.DataPoints
	case metricdata.Gauge[int64]:
		all = data.DataPoints
	}

	for _, p := range all {
		if v, found := p.Attributes.Value(attr.Key); found && v == attr.Value {
			got = append(got, p)
		}
	}

	return got
}

// restoreGlobals puts OpenTelemetry's global providers back when the test ends.
func restoreGlobals(t *testing.T) {
	t.Helper()

	tp := otel.GetTracerProvider() //nolint:forbidigo // the test restores the global it changes
	mp := otel.GetMeterProvider()  //nolint:forbidigo // the test restores the global it changes

	t.Cleanup(func() {
		otel.SetTracerProvider(tp) //nolint:forbidigo // restores the global the test changes
		otel.SetMeterProvider(mp)  //nolint:forbidigo // restores the global the test changes
	})
}

// authority is a private CA for TLS tests.
type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

// newAuthority returns a self-signed CA.
func newAuthority(t *testing.T) authority {
	t.Helper()

	key := newKey(t)
	tmpl := &x509.Certificate{
		SerialNumber:          serial(t),
		Subject:               pkix.Name{CommonName: "mysqlclient test CA"},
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

	return authority{cert: cert, key: key, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

// issue writes a server certificate for localhost, 127.0.0.1 and names, its key and the CA to dir, and returns their
// paths.
func (a authority) issue(t *testing.T, dir string, names ...string) (string, string, string) {
	t.Helper()

	key := newKey(t)
	tmpl := &x509.Certificate{
		SerialNumber: serial(t),
		Subject:      pkix.Name{CommonName: "localhost"},
		DNSNames:     append([]string{"localhost"}, names...),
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

	ca := writeFile(t, dir, "ca.pem", string(a.pem))
	cert := writeFile(t, dir, "server.crt", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
	keyPath := writeFile(
		t,
		dir,
		"server.key",
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})),
	)

	return ca, cert, keyPath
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

// syncBuffer is a bytes.Buffer safe for the concurrent writes of a logger shared with a pool's goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// assertCodeNotMessage asserts that secret appears in no span's attributes, events or status description, and that a
// failed span carries code.
func assertCodeNotMessage(t *testing.T, spans []sdktrace.ReadOnlySpan, secret, code string) {
	t.Helper()

	var sawCode bool

	for _, span := range spans {
		assert.NotContains(t, span.Status().Description, secret, "span %q status", span.Name())

		attrs := span.Attributes()

		for _, event := range span.Events() {
			assert.NotContains(t, event.Name, secret, "span %q event", span.Name())

			attrs = append(attrs, event.Attributes...)
		}

		for _, attr := range attrs {
			assert.NotContains(t, attr.Value.String(), secret, "span %q, attribute %s", span.Name(), attr.Key)

			if attr.Value.String() == code {
				sawCode = true
			}
		}
	}

	assert.True(t, sawCode, "a span carries the error code %s", code)
}
