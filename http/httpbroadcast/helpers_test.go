package httpbroadcast_test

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
	"math/big"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"go.saifmahmud.name/pkg/broadcast/framepb"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpbroadcast"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// self is the sender's own address in tests: a loopback address, so the backend recognises it as its own.
const self = "127.0.0.1"

// resolver is a Resolver answering from a list the test sets, counting lookups.
type resolver struct {
	mu      sync.Mutex
	addrs   []string
	err     error
	lookups atomic.Int32
}

// LookupHost returns the addresses the test set.
func (r *resolver) LookupHost(context.Context, string) ([]string, error) {
	r.lookups.Add(1)

	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.addrs), r.err
}

// set replaces the addresses the resolver answers with.
func (r *resolver) set(addrs ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.addrs = addrs
}

// network maps the addresses a resolver answers with to local listeners, whatever port is dialled, standing in for a
// cluster whose replicas share one port on different addresses. It counts dials per address. timeout bounds each
// exchange of the clients it builds; zero leaves them unbounded.
type network struct {
	timeout time.Duration

	mu    sync.Mutex
	hosts map[string]string
	dials map[string]int
}

// newNetwork returns an empty network.
func newNetwork() *network {
	return &network{hosts: map[string]string{}, dials: map[string]int{}}
}

// route sends every connection to host to addr.
func (n *network) route(host string, addr net.Addr) {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.hosts[host] = addr.String()
}

// dialled returns how many connections were dialled to host.
func (n *network) dialled(host string) int {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.dials[host]
}

// dial connects to the listener routed for addr's host, or to a closed port when none is.
func (n *network) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}

	n.mu.Lock()
	n.dials[host]++
	target, ok := n.hosts[host]
	n.mu.Unlock()

	if !ok {
		target = "127.0.0.1:1"
	}

	var d net.Dialer

	return d.DialContext(ctx, network, target)
}

// clients returns an httpclient.Provider whose clients dial through n, with n's timeout.
func (n *network) clients() httpclient.Provider {
	return func(httpclient.Spec, ...httpclient.Option) (*http.Client, error) {
		return &http.Client{
			Timeout:   n.timeout,
			Transport: &http.Transport{DialContext: n.dial},
		}, nil
	}
}

// realClients returns httpclient's own Provider, so each client's TLS is built from its Config as in production, with
// every client's transport dialling through n. The Provider is given no telemetry, so its transport isn't wrapped.
func (n *network) realClients() httpclient.Provider {
	next := httpclient.NewProvider(httpclient.ProviderParams{})

	return func(spec httpclient.Spec, opts ...httpclient.Option) (*http.Client, error) {
		c, err := next(spec, opts...)
		if err != nil {
			return nil, err
		}

		transport, ok := c.Transport.(*http.Transport)

		if !ok {
			return nil, errors.New("httpclient built a wrapped transport")
		}

		transport.DialContext = n.dial

		return c, nil
	}
}

// servers is a real httpserver.Provider binding every server on 127.0.0.1:0, whatever port its Config names: tests
// configure matching fixed ports, which validation requires, and reach each server through a network routing by
// host, so the port dialled never matters.
func servers() httpserver.Provider {
	return onAnyPort(httpserver.NewProvider(httpserver.ProviderParams{}))
}

// onAnyPort returns next, building every server on port 0.
func onAnyPort(next httpserver.Provider) httpserver.Provider {
	return func(spec httpserver.Spec, opts ...httpserver.Option) (*httpserver.Server, error) {
		spec.Config.Port = 0

		return next(spec, opts...)
	}
}

// capture records every server a Provider builds, and the Spec it was built from.
type capture struct {
	mu    sync.Mutex
	built []*httpserver.Server
	specs []httpserver.Spec
}

// provider returns next, building every server on port 0 as servers does, and recording what it builds.
func (c *capture) provider(next httpserver.Provider) httpserver.Provider {
	next = onAnyPort(next)

	return func(spec httpserver.Spec, opts ...httpserver.Option) (*httpserver.Server, error) {
		s, err := next(spec, opts...)
		if err == nil {
			c.mu.Lock()
			c.built = append(c.built, s)
			c.specs = append(c.specs, spec)
			c.mu.Unlock()
		}

		return s, err
	}
}

// addrs returns the addresses the recorded servers bound.
func (c *capture) addrs() []net.Addr {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := make([]net.Addr, 0, len(c.built))

	for _, s := range c.built {
		out = append(out, s.Addr())
	}

	return out
}

// keys returns literal pre-shared keys.
func keys(values ...string) []configvalue.String {
	out := make([]configvalue.String, 0, len(values))

	for _, v := range values {
		out = append(out, configvalue.Literal(v))
	}

	return out
}

// subscribeOn returns a subscribe Config for a plaintext server on 127.0.0.1:8080, matching publishTo, accepting keys.
// Test servers bind on port 0 whatever it says (see servers). The shutdown timeout stays at httpserver's default:
// net/http counts a connection that was accepted but never sent a request as active until it's 5s old, and a
// heartbeat cancelled as an app stops can leave one behind.
func subscribeOn(accepted ...string) httpbroadcast.SubscribeConfig {
	return httpbroadcast.SubscribeConfig{
		Host: "127.0.0.1", Port: 8080,
		PreSharedKeys: keys(accepted...),
	}
}

// publishTo returns a publish Config for the service peers on port 8080, sending key when it's set.
func publishTo(key string) httpbroadcast.PublishConfig {
	cfg := httpbroadcast.PublishConfig{Service: "peers", Port: 8080}

	if key != "" {
		cfg.PreSharedKeys = keys(key)
	}

	return cfg
}

// fastRetries returns Settings whose retries wait at most 10ms, so tests that retry a peer stay quick.
func fastRetries() httpbroadcast.Settings {
	return httpbroadcast.Settings{Publish: httpbroadcast.PublishSettings{RetryMaxDelay: 10 * time.Millisecond}}
}

// frame returns an encoded frame on topic.
func frame(t *testing.T, topic string) []byte {
	t.Helper()

	b, err := proto.Marshal(
		&framepb.Frame{Topic: topic, Origin: "test", ContentType: "application/json", Body: []byte(`"k"`)},
	)
	require.NoError(t, err)

	return b
}

// authority is a private CA for TLS tests, with PEM-encoded key pairs it issued.
type authority struct {
	cert    *x509.Certificate
	key     *ecdsa.PrivateKey
	certPEM []byte
	pool    *x509.CertPool
}

// newAuthority returns a self-signed CA.
func newAuthority(t *testing.T) authority {
	t.Helper()

	key := newKey(t)
	tmpl := &x509.Certificate{
		SerialNumber:          serial(t),
		Subject:               pkix.Name{CommonName: "httpbroadcast test CA"},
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

	return authority{cert: cert, key: key, certPEM: encode("CERTIFICATE", der), pool: pool}
}

// issue returns a PEM certificate and key for 127.0.0.1 and dnsNames, usable by a server and by a client.
func (a authority) issue(t *testing.T, dnsNames ...string) ([]byte, []byte) {
	t.Helper()

	return a.issueFor(t, []net.IP{net.IPv4(127, 0, 0, 1)}, dnsNames...)
}

// issueFor returns a PEM certificate and key for ips and dnsNames, usable by a server and by a client. With no ips, a
// peer verifies it by name alone, as replicas dialled by address with a shared server name do.
func (a authority) issueFor(t *testing.T, ips []net.IP, dnsNames ...string) ([]byte, []byte) {
	t.Helper()

	key := newKey(t)
	tmpl := &x509.Certificate{
		SerialNumber: serial(t),
		Subject:      pkix.Name{CommonName: "replica"},
		IPAddresses:  ips,
		DNSNames:     dnsNames,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.cert, &key.PublicKey, a.key)
	require.NoError(t, err)

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	return encode("CERTIFICATE", der), encode("PRIVATE KEY", keyDER)
}

// client returns an HTTPS client trusting a, presenting a client certificate a issued for dnsNames when withCert is
// set.
func (a authority) client(t *testing.T, withCert bool, dnsNames ...string) *http.Client {
	t.Helper()

	cfg := &tls.Config{RootCAs: a.pool, MinVersion: tls.VersionTLS12}

	if withCert {
		certPEM, keyPEM := a.issue(t, dnsNames...)

		pair, err := tls.X509KeyPair(certPEM, keyPEM)
		require.NoError(t, err)

		cfg.Certificates = []tls.Certificate{pair}
	}

	return &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}, Timeout: 5 * time.Second}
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

// encode returns der as a PEM block of blockType.
func encode(blockType string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der})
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
