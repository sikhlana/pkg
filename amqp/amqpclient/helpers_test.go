package amqpclient_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wagslane/go-rabbitmq"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
)

// build builds a connection for spec through p, with opts, and closes it at the end of the test unless the test closed
// it already.
func build(
	t *testing.T,
	p amqpclient.ProviderParams,
	spec amqpclient.Spec,
	opts ...amqpclient.Option,
) *rabbitmq.Conn {
	t.Helper()

	conn, err := amqpclient.NewProvider(p)(spec, opts...)
	require.NoError(t, err)
	t.Cleanup(func() {
		if !conn.IsClosed() {
			_ = conn.Close()
		}
	})

	return conn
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

// refusingAddr returns a 127.0.0.1 address that turns every connection away for the whole test: its listener resets
// each connection as soon as it's accepted. Holding the port, rather than freeing it, means no other socket can take
// it while the test runs.
func refusingAddr(t *testing.T) string {
	t.Helper()

	l, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	go func() {
		for {
			conn, acceptErr := l.AcceptTCP()
			if acceptErr != nil {
				return
			}

			_ = conn.SetLinger(0) // close with a reset, not a FIN
			_ = conn.Close()
		}
	}()

	return l.Addr().String()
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

// silentListener accepts connections on 127.0.0.1 and never writes to them, as a broker that stalls after accepting
// TCP. It returns its address.
func silentListener(t *testing.T) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	var (
		mu    sync.Mutex
		conns []net.Conn
	)

	go func() {
		for {
			conn, acceptErr := l.Accept()
			if acceptErr != nil {
				return
			}

			mu.Lock()

			conns = append(conns, conn)
			mu.Unlock()

			go func() { _, _ = io.Copy(io.Discard, conn) }()
		}
	}()

	t.Cleanup(func() {
		_ = l.Close()

		mu.Lock()
		defer mu.Unlock()

		for _, conn := range conns {
			_ = conn.Close()
		}
	})

	return l.Addr().String()
}

// deafListener accepts connections on 127.0.0.1, completing the TLS handshake with cfg unless it's nil, and never reads
// from them afterwards, as a broker under a memory alarm or one the network has cut off. It returns its address.
func deafListener(t *testing.T, cfg *tls.Config) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	done := make(chan struct{})

	go func() {
		for {
			conn, acceptErr := l.Accept()
			if acceptErr != nil {
				return
			}

			go func() {
				defer func() { _ = conn.Close() }()

				if cfg != nil {
					_ = tls.Server(conn, cfg).HandshakeContext(t.Context())
				}

				<-done
			}()
		}
	}()

	t.Cleanup(func() {
		_ = l.Close()

		close(done)
	})

	return l.Addr().String()
}

// AMQP 0-9-1 connection class methods the fake broker speaks.
const (
	classConnection = 10
	methodStart     = 10
	methodTune      = 30
	methodOpenOK    = 41
	methodClose     = 50
	methodCloseOK   = 51
	frameMethod     = 1
	frameEnd        = 0xCE
)

// fakeBroker accepts AMQP connections on 127.0.0.1 and completes the handshake for any credentials, then reads and
// discards frames until the client closes the connection, which it answers. It returns its address.
func fakeBroker(t *testing.T) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		conns []net.Conn
	)

	wg.Go(func() {
		for {
			conn, acceptErr := l.Accept()
			if acceptErr != nil {
				return
			}

			mu.Lock()

			conns = append(conns, conn)
			mu.Unlock()

			wg.Go(func() { serveFake(conn) })
		}
	})

	t.Cleanup(func() {
		_ = l.Close()

		mu.Lock()

		for _, conn := range conns {
			_ = conn.Close()
		}

		mu.Unlock()
		wg.Wait()
	})

	return l.Addr().String()
}

// serveFake runs the broker side of one connection until it's closed.
func serveFake(conn net.Conn) {
	defer func() { _ = conn.Close() }()

	header := make([]byte, 8)

	if _, err := io.ReadFull(conn, header); err != nil {
		return
	}

	var start bytes.Buffer

	start.Write([]byte{0, 9})        // protocol version 0-9
	writeUint32(&start, 0)           // server properties: an empty table
	writeLongString(&start, "PLAIN") // mechanisms
	writeLongString(&start, "en_US") // locales

	if writeMethod(conn, methodStart, start.Bytes()) != nil {
		return
	}

	if _, err := readMethod(conn); err != nil { // start-ok
		return
	}

	var tune bytes.Buffer

	_ = binary.Write(&tune, binary.BigEndian, uint16(2047))   // channel max
	_ = binary.Write(&tune, binary.BigEndian, uint32(131072)) // frame max
	_ = binary.Write(&tune, binary.BigEndian, uint16(60))     // heartbeat

	if writeMethod(conn, methodTune, tune.Bytes()) != nil {
		return
	}

	if _, err := readMethod(conn); err != nil { // tune-ok
		return
	}

	if _, err := readMethod(conn); err != nil { // open
		return
	}

	if writeMethod(conn, methodOpenOK, []byte{0}) != nil {
		return
	}

	for {
		method, err := readMethod(conn)
		if err != nil {
			return
		}

		if method == methodClose {
			_ = writeMethod(conn, methodCloseOK, nil)

			return
		}
	}
}

// readMethod reads frames until a connection method frame, returning its method id. Heartbeats are skipped.
func readMethod(conn net.Conn) (uint16, error) {
	for {
		header := make([]byte, 7)

		if _, err := io.ReadFull(conn, header); err != nil {
			return 0, err
		}

		payload := make([]byte, binary.BigEndian.Uint32(header[3:])+1)

		if _, err := io.ReadFull(conn, payload); err != nil {
			return 0, err
		}

		if header[0] == frameMethod && len(payload) >= 5 {
			return binary.BigEndian.Uint16(payload[2:4]), nil
		}
	}
}

// writeMethod writes a connection method frame on channel 0.
func writeMethod(conn net.Conn, method uint16, args []byte) error {
	var payload bytes.Buffer

	_ = binary.Write(&payload, binary.BigEndian, uint16(classConnection))
	_ = binary.Write(&payload, binary.BigEndian, method)
	payload.Write(args)

	var frame bytes.Buffer

	frame.WriteByte(frameMethod)
	_ = binary.Write(&frame, binary.BigEndian, uint16(0))
	writeUint32(&frame, uint32(payload.Len()))
	frame.Write(payload.Bytes())
	frame.WriteByte(frameEnd)

	_, err := conn.Write(frame.Bytes())

	return err
}

func writeUint32(b *bytes.Buffer, n uint32) {
	_ = binary.Write(b, binary.BigEndian, n)
}

func writeLongString(b *bytes.Buffer, s string) {
	writeUint32(b, uint32(len(s)))
	b.WriteString(s)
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
		Subject:               pkix.Name{CommonName: "amqpclient test CA"},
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

// leaf returns a server certificate and key, PEM-encoded, for dnsNames and ips.
func (a authority) leaf(t *testing.T, dnsNames []string, ips []net.IP) ([]byte, []byte) {
	t.Helper()

	key := newKey(t)
	tmpl := &x509.Certificate{
		SerialNumber: serial(t),
		Subject:      pkix.Name{CommonName: "amqpclient test server"},
		DNSNames:     dnsNames,
		IPAddresses:  ips,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.cert, &key.PublicKey, a.key)
	require.NoError(t, err)

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
}

// issue writes a server certificate for localhost and 127.0.0.1, its key and the CA to dir, and returns their paths.
func (a authority) issue(t *testing.T, dir string) (string, string, string) {
	t.Helper()

	cert, key := a.leaf(t, []string{"localhost"}, []net.IP{net.IPv4(127, 0, 0, 1)})

	return writeFile(t, dir, "ca.pem", string(a.pem)),
		writeFile(t, dir, "server.crt", string(cert)),
		writeFile(t, dir, "server.key", string(key))
}

// tlsListener serves TLS handshakes on 127.0.0.1 with a certificate a issues for dnsName alone, then holds each
// connection open. It returns its address.
func (a authority) tlsListener(t *testing.T, dnsName string) string {
	t.Helper()

	certPEM, keyPEM := a.leaf(t, []string{dnsName}, nil)

	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, err)

	l, err := tls.Listen(
		"tcp",
		"127.0.0.1:0",
		&tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12},
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	go func() {
		for {
			conn, acceptErr := l.Accept()
			if acceptErr != nil {
				return
			}

			go func() {
				defer func() { _ = conn.Close() }()

				_, _ = io.Copy(io.Discard, conn)
			}()
		}
	}()

	return l.Addr().String()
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

// syncBuffer is a bytes.Buffer safe for the concurrent writes of a logger shared with a connection's goroutines.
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
