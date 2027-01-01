package socks5dialer_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/things-go/go-socks5"
)

const (
	// eventually is how long a test waits for something that happens in the background.
	eventually = 30 * time.Second

	// poll is how often it looks.
	poll = 5 * time.Millisecond
)

// proxy is a SOCKS5 proxy on 127.0.0.1. It takes no credentials until the test sets some.
type proxy struct {
	addr string

	mu             sync.Mutex
	user, password string
	asked          []string // the host names it was asked to resolve
	refused        string   // the one host its rules refuse
	conns          map[net.Conn]struct{}
	accepted       int
}

// startProxy starts a proxy that stops when the test ends. With credentials, it lets nobody else in.
func startProxy(t *testing.T, credentials ...string) *proxy {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	p := &proxy{addr: ln.Addr().String(), conns: map[net.Conn]struct{}{}}
	options := []socks5.Option{socks5.WithResolver(p), socks5.WithRule(p)}

	if len(credentials) == 2 {
		p.user, p.password = credentials[0], credentials[1]

		options = append(options, socks5.WithCredential(p))
	}

	server := socks5.NewServer(options...)

	var serving sync.WaitGroup

	serving.Go(func() { _ = server.Serve(&counting{Listener: ln, proxy: p}) })

	t.Cleanup(func() {
		_ = ln.Close()

		serving.Wait()
	})

	return p
}

// counting is a listener that tells the proxy what it accepts.
type counting struct {
	net.Listener

	proxy *proxy
}

func (c *counting) Accept() (net.Conn, error) {
	conn, err := c.Listener.Accept()
	if err != nil {
		return nil, err
	}

	c.proxy.mu.Lock()
	defer c.proxy.mu.Unlock()

	in := &counted{TCPConn: conn.(*net.TCPConn), proxy: c.proxy}

	c.proxy.accepted++
	c.proxy.conns[in] = struct{}{}

	return in, nil
}

// counted is a connection that leaves the proxy's as it closes. It can still end one direction at a time, which go-socks5
// does when the other side has.
type counted struct {
	*net.TCPConn

	proxy *proxy
}

func (c *counted) Close() error {
	c.proxy.mu.Lock()
	defer c.proxy.mu.Unlock()

	delete(c.proxy.conns, c)

	return c.TCPConn.Close()
}

// Valid reports whether the credentials are the proxy's.
func (p *proxy) Valid(user, password, _ string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	return user == p.user && password == p.password
}

// Resolve resolves every name to 127.0.0.1, as nothing else does.
func (p *proxy) Resolve(ctx context.Context, name string) (context.Context, net.IP, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.asked = append(p.asked, name)

	return ctx, net.IPv4(127, 0, 0, 1), nil
}

// Allow refuses the host the test chose.
func (p *proxy) Allow(ctx context.Context, req *socks5.Request) (context.Context, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	return ctx, p.refused == "" || req.RawDestAddr.FQDN != p.refused
}

// rotate changes the password the proxy accepts.
func (p *proxy) rotate(password string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.password = password
}

// refuse makes the proxy's rules refuse host.
func (p *proxy) refuse(host string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.refused = host
}

// names returns the names the proxy was asked to resolve.
func (p *proxy) names() []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	return append([]string(nil), p.asked...)
}

// connections returns how many connections the proxy accepted, and how many are open.
func (p *proxy) connections() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.accepted, len(p.conns)
}

// greeting is what every server on the far side says first.
const greeting = "hello"

// greeter starts a server on 127.0.0.1 that says greeting to whoever connects and then echoes, and returns its port.
func greeter(t *testing.T) string {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}

			go func() {
				defer conn.Close()

				_, _ = io.WriteString(conn, greeting)
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()

	_, port, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)

	return port
}

// requireGreeted requires that conn reached a greeter.
func requireGreeted(t *testing.T, conn net.Conn) {
	t.Helper()

	got := make([]byte, len(greeting))

	_, err := io.ReadFull(conn, got)
	require.NoError(t, err)
	require.Equal(t, greeting, string(got))
}

// silent returns the address of a proxy that accepts connections and says nothing, and a channel that gets what each
// client sends first.
func silent(t *testing.T) (string, <-chan []byte) {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	sent := make(chan []byte, 8)

	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}

			go func() {
				defer conn.Close()

				first := make([]byte, 64)

				n, readErr := conn.Read(first)
				if readErr == nil {
					sent <- first[:n]
				}

				_, _ = io.Copy(io.Discard, conn)
			}()
		}
	}()

	return ln.Addr().String(), sent
}

// writePassword writes contents to a new password file and returns its path.
func writePassword(t *testing.T, contents string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "password")
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))

	return path
}

// logs keeps the records written to its logger.
type logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p.
func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.buf.Write(p)
}

// String returns what was logged so far.
func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.buf.String()
}

// logger returns a logger that writes every record to l.
func (l *logs) logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// errImpatient is why a test cancels a context.
var errImpatient = errors.New("lost patience")
