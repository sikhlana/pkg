package httpclient_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpclient"
)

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
		Subject:               pkix.Name{CommonName: "httpclient test CA"},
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

// issue returns a server certificate valid for 127.0.0.1, and for names.
func (a authority) issue(t *testing.T, names ...string) tls.Certificate {
	t.Helper()

	key := newKey(t)
	tmpl := &x509.Certificate{
		SerialNumber: serial(t),
		Subject:      pkix.Name{CommonName: "server"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		DNSNames:     names,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.cert, &key.PublicKey, a.key)
	require.NoError(t, err)

	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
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

// tlsServer starts a TLS server for h on 127.0.0.1:0 with a certificate the authority issued, valid for names too,
// offering HTTP/2 and HTTP/1.1 through ALPN, and closes it at the end of the test.
func tlsServer(t *testing.T, a authority, h http.Handler, names ...string) *httptest.Server {
	t.Helper()

	srv := httptest.NewUnstartedServer(h)
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{a.issue(t, names...)},
		NextProtos:   []string{"h2", "http/1.1"},
		MinVersion:   tls.VersionTLS12,
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	return srv
}

// server starts a plaintext server for h on 127.0.0.1:0 and closes it at the end of the test.
func server(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	return srv
}

// proxy is a forward proxy for plain HTTP targets: it answers every request itself with its label, and records the
// host each request was for and the credentials it carried.
type proxy struct {
	label string
	srv   *httptest.Server

	mu    sync.Mutex
	hosts []string
	users []string
}

// newProxy starts a proxy on 127.0.0.1:0 labelled label, and closes it at the end of the test.
func newProxy(t *testing.T, label string) *proxy {
	t.Helper()

	p := &proxy{label: label}
	p.srv = server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var user []byte

		if encoded, found := strings.CutPrefix(r.Header.Get("Proxy-Authorization"), "Basic "); found {
			user, _ = base64.StdEncoding.DecodeString(encoded)
		}

		p.mu.Lock()
		p.hosts = append(p.hosts, r.URL.Host)
		p.users = append(p.users, string(user))
		p.mu.Unlock()

		_, _ = io.WriteString(w, "via "+p.label)
	}))

	return p
}

// url returns the proxy's URL, with user information when user isn't nil.
func (p *proxy) url(user *url.Userinfo) string {
	u, err := url.Parse(p.srv.URL)
	if err != nil {
		panic(err)
	}

	u.User = user

	return u.String()
}

// seen returns the hosts the proxy received requests for, and the user:password each carried, empty for none.
func (p *proxy) seen() ([]string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	return slices.Clone(p.hosts), slices.Clone(p.users)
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

// build builds a client for spec through a Provider logging to logger, with opts.
func build(t *testing.T, spec httpclient.Spec, logger *slog.Logger, opts ...httpclient.Option) *http.Client {
	t.Helper()

	c, err := httpclient.NewProvider(httpclient.ProviderParams{Logger: logger})(spec, opts...)
	require.NoError(t, err)

	return c
}

// get requests rawURL with c and returns the status code and body.
func get(t *testing.T, c *http.Client, rawURL string) (int, string) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, rawURL, nil)
	require.NoError(t, err)

	resp, err := c.Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp.StatusCode, string(body)
}

// chooseProxy returns the proxy c's transport chooses for rawURL, nil for none.
func chooseProxy(t *testing.T, c *http.Client, rawURL string) *url.URL {
	t.Helper()

	transport, isTransport := c.Transport.(*http.Transport)
	require.True(t, isTransport)

	if transport.Proxy == nil {
		return nil
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, rawURL, nil)
	require.NoError(t, err)

	u, err := transport.Proxy(req)
	require.NoError(t, err)

	return u
}

// fileURI returns a value backed by path as a file: URI, as an operator would give it. path must be absolute.
func fileURI[T any](path string) configvalue.Value[T] {
	var v configvalue.Value[T]

	if err := v.UnmarshalText([]byte("file://" + path)); err != nil {
		panic(err)
	}

	return v
}

// writeProxyFile writes contents to a file named proxy in dir, replacing it, and returns its path.
func writeProxyFile(t *testing.T, dir, contents string) string {
	t.Helper()

	path := filepath.Join(dir, "proxy")
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))

	return path
}
