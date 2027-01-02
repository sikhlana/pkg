package sshdialer_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/ssh/sshclient"
)

const (
	// eventually is how long a test waits for something that happens in the background.
	eventually = 30 * time.Second

	// poll is how often it looks.
	poll = 5 * time.Millisecond
)

// gate holds whoever passes it while it's shut.
type gate struct {
	mu     sync.Mutex
	opened chan struct{}
}

// newGate returns an open gate.
func newGate() *gate {
	g := &gate{opened: make(chan struct{})}
	close(g.opened)

	return g
}

// shut makes later passes wait.
func (g *gate) shut() {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.opened = make(chan struct{})
}

// open lets everyone through. Opening an open gate does nothing.
func (g *gate) open() {
	g.mu.Lock()
	defer g.mu.Unlock()

	select {
	case <-g.opened:
	default:
		close(g.opened)
	}
}

// pass waits until the gate is open.
func (g *gate) pass() {
	g.mu.Lock()
	opened := g.opened
	g.mu.Unlock()

	<-opened
}

// gatedConn is a connection that goes silent while its gate is shut, and stays open.
type gatedConn struct {
	net.Conn

	gate *gate
}

// Read reads from the connection, holding what it read while the gate is shut.
func (c *gatedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.gate.pass()

	return n, err
}

// Write writes to the connection once the gate is open.
func (c *gatedConn) Write(p []byte) (int, error) {
	c.gate.pass()

	return c.Conn.Write(p)
}

// key is a private key as an operator has it, and as a server knows it.
type key struct {
	signer ssh.Signer
	pem    []byte
}

func newKey(t *testing.T) key {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	signer, err := ssh.NewSignerFromKey(private)
	require.NoError(t, err)

	block, err := ssh.MarshalPrivateKey(private, "")
	require.NoError(t, err)

	return key{signer: signer, pem: pem.EncodeToMemory(block)}
}

// server is an SSH server on 127.0.0.1 that forwards connections, and that a test can stall, silence, take down and
// bring back at the same address.
type server struct {
	addr string
	host key

	// answers is shut to silence the server: it accepts connections and says nothing, then or later.
	answers *gate

	wg sync.WaitGroup

	mu       sync.Mutex
	user     key               // whose key it accepts
	hosts    map[string]string // the addresses only it resolves, each with the address it really dials
	down     bool
	drops    int // how many requests to forward drop the connection they come on
	conns    map[net.Conn]struct{}
	accepted int
	clients  int
	offers   int
}

// startServer starts a server that stops when the test ends.
func startServer(t *testing.T) *server {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	s := &server{
		addr:    ln.Addr().String(),
		host:    newKey(t),
		answers: newGate(),
		user:    newKey(t),
		hosts:   map[string]string{},
		conns:   map[net.Conn]struct{}{},
	}

	s.wg.Go(func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}

			s.wg.Go(func() { s.serve(conn) })
		}
	})

	t.Cleanup(func() {
		_ = ln.Close()

		s.answers.open()
		s.stop()
		s.wg.Wait()
	})

	return s
}

// stop takes the server down: it drops every connection, and refuses the next ones until it's back.
func (s *server) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.down = true

	for conn := range s.conns {
		_ = conn.Close()
	}
}

// start brings the server back.
func (s *server) start() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.down = false
}

// restart drops every connection, as a server that restarts does.
func (s *server) restart() {
	s.stop()
	s.start()
}

// accept makes the server accept k's holder, and nobody else.
func (s *server) accept(k key) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.user = k
}

// resolve gives the server the name host, for a server that really listens at addr.
func (s *server) resolve(host, addr string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.hosts[host] = addr
}

// seen returns how many connections the server was offered, and how many clients it let in.
func (s *server) seen() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.accepted, s.clients
}

// offered returns how many keys the server was offered.
func (s *server) offered() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.offers
}

// dropAtForward makes the next n requests to forward a connection drop the one they come on.
func (s *server) dropAtForward(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.drops = n
}

// drop reports whether a request to forward drops its connection.
func (s *server) drop() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.drops == 0 {
		return false
	}

	s.drops--

	return true
}

// enter takes conn in, unless the server is down.
func (s *server) enter(conn net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.accepted++

	if s.down {
		return false
	}

	s.conns[conn] = struct{}{}

	return true
}

// serve serves one connection until it ends.
func (s *server) serve(conn net.Conn) {
	defer conn.Close()

	if !s.enter(conn) {
		return
	}

	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()

		delete(s.conns, conn)
	}()

	config := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, offered ssh.PublicKey) (*ssh.Permissions, error) {
			s.mu.Lock()
			defer s.mu.Unlock()

			s.offers++

			if !bytes.Equal(offered.Marshal(), s.user.signer.PublicKey().Marshal()) {
				return nil, errors.New("unknown key")
			}

			return &ssh.Permissions{}, nil
		},

		// It's called before the client is told, so whoever sees a client connected finds it counted.
		AuthLogCallback: func(_ ssh.ConnMetadata, _ string, err error) {
			s.mu.Lock()
			defer s.mu.Unlock()

			if err == nil {
				s.clients++
			}
		},
	}
	config.AddHostKey(s.host.signer)

	_, channels, requests, err := ssh.NewServerConn(&gatedConn{Conn: conn, gate: s.answers}, config)
	if err != nil {
		return
	}

	s.wg.Go(func() {
		for req := range requests {
			_ = req.Reply(false, nil) // how servers answer a keepalive
		}
	})

	for channel := range channels {
		if s.drop() {
			_ = conn.Close()

			continue
		}

		s.wg.Go(func() { s.forward(channel) })
	}
}

// forward opens the connection the client asked for and copies between the two.
func (s *server) forward(newChannel ssh.NewChannel) {
	var msg struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}

	if err := ssh.Unmarshal(newChannel.ExtraData(), &msg); err != nil {
		_ = newChannel.Reject(ssh.ConnectionFailed, err.Error())

		return
	}

	addr := net.JoinHostPort(msg.Host, strconv.Itoa(int(msg.Port)))

	s.mu.Lock()
	if target, known := s.hosts[addr]; known {
		addr = target
	}

	s.mu.Unlock()

	target, err := net.Dial("tcp", addr)
	if err != nil {
		_ = newChannel.Reject(ssh.ConnectionFailed, "connect failed")

		return
	}
	defer target.Close()

	channel, requests, err := newChannel.Accept()
	if err != nil {
		return
	}

	delivered := make(chan struct{})

	go func() {
		ssh.DiscardRequests(requests)

		// The client has closed the connection, and as with sshd what it sent before that still arrives.
		<-delivered

		_ = target.Close()
	}()

	var copies sync.WaitGroup

	// Each direction ends by itself, as with sshd.
	copies.Go(func() {
		defer close(delivered)

		_, _ = io.Copy(target, channel)
		_ = target.(*net.TCPConn).CloseWrite()
	})
	copies.Go(func() {
		_, _ = io.Copy(channel, target)
		_ = channel.CloseWrite()
	})
	copies.Wait()

	_ = channel.Close()
}

// config returns the config of an SSH client that the server lets in.
func (s *server) config(t *testing.T) sshclient.Config {
	t.Helper()

	return s.configKnowing(t, s.host)
}

// configKnowing returns the server's config with a known hosts file that lists host as its key.
func (s *server) configKnowing(t *testing.T, host key) sshclient.Config {
	t.Helper()

	s.mu.Lock()
	defer s.mu.Unlock()

	return sshclient.Config{
		Addrs:          []string{s.addr},
		User:           "deploy",
		Key:            configvalue.Literal(s.user.pem),
		KnownHostsFile: writeFile(t, "known_hosts", knownhosts.Line([]string{s.addr}, host.signer.PublicKey())),
	}
}

// connect connects to s, and closes the client when the test ends.
func connect(t *testing.T, s *server) *sshclient.Client {
	t.Helper()

	client, err := sshclient.NewProvider(sshclient.ProviderParams{})(t.Context(), sshclient.Spec{Config: s.config(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	return client
}

// greeting is what every server on the far side says first.
const greeting = "hello"

// greeter starts a server that says greeting to whoever connects and then echoes, and returns its address.
func greeter(t *testing.T) string {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	var serving sync.WaitGroup

	serving.Go(func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}

			serving.Go(func() {
				defer conn.Close()

				_, _ = io.WriteString(conn, greeting)
				_, _ = io.Copy(conn, conn)
			})
		}
	})

	t.Cleanup(func() { _ = ln.Close() })

	return ln.Addr().String()
}

// requireGreeted requires that conn reached a greeter.
func requireGreeted(t *testing.T, conn net.Conn) {
	t.Helper()

	got := make([]byte, len(greeting))

	_, err := io.ReadFull(conn, got)
	require.NoError(t, err)
	require.Equal(t, greeting, string(got))
}

// watchedContext says when something waits for it to end.
type watchedContext struct {
	context.Context

	once    sync.Once
	waiting chan struct{}
}

func watch(ctx context.Context) *watchedContext {
	return &watchedContext{Context: ctx, waiting: make(chan struct{})}
}

// Done returns the context's channel, which only something about to wait for it asks for.
func (c *watchedContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })

	return c.Context.Done()
}

// goroutines counts the goroutines that work started, whatever else the test binary runs at the same time.
type goroutines struct{ label string }

// track runs work, and returns a count of the goroutines it left, which carry a label they pass on.
func track(t *testing.T, work func()) goroutines {
	t.Helper()

	pprof.Do(t.Context(), pprof.Labels("sshdialer", t.Name()), func(context.Context) { work() })

	return goroutines{label: t.Name()}
}

// requireNone waits until every one of the goroutines has ended.
func (g goroutines) requireNone(t *testing.T) {
	t.Helper()

	require.Eventually(t, func() bool { return len(g.left()) == 0 }, eventually, poll, "goroutines left behind")
}

// left returns the stacks of those of the goroutines that are still running.
func (g goroutines) left() []string {
	var profile strings.Builder

	if err := pprof.Lookup("goroutine").WriteTo(&profile, 1); err != nil {
		panic(err)
	}

	label := fmt.Sprintf("%q:%q", "sshdialer", g.label)

	return slices.DeleteFunc(strings.Split(profile.String(), "\n\n"), func(entry string) bool {
		return !strings.Contains(entry, label)
	})
}

// writeFile writes contents to a new file and returns its path.
func writeFile(t *testing.T, name, contents string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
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

// reconnects returns the records of a reconnect.
func (l *logs) reconnects(t *testing.T) []map[string]any {
	t.Helper()

	var found []map[string]any

	for line := range strings.Lines(l.String()) {
		var record map[string]any

		require.NoError(t, json.Unmarshal([]byte(line), &record))

		if record[slog.MessageKey] == reconnected {
			found = append(found, record)
		}
	}

	return found
}
