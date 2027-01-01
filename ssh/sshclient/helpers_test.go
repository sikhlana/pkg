package sshclient_test

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/skeema/knownhosts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/ssh/sshclient"
)

const (
	// eventually is how long a test waits for something that happens in the background.
	eventually = 10 * time.Second

	// poll is how often it looks.
	poll = 5 * time.Millisecond

	// prompt is the longest something that mustn't wait for a server may take, well under every timeout a test sets for
	// what it mustn't wait for.
	prompt = 3 * time.Second
)

// The steps of a connection a server can hold, count and drop the connection at.
const (
	stepSession = "session"
	stepExec    = "exec"
	stepForward = "direct-tcpip"

	stepKeepAlive = "keepalive@openssh.com"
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

// gatedConn is a connection that goes silent while its gate is shut: nothing more is read from it or written to it, and
// it stays open.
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

// program is a command a server was asked to run.
type program struct {
	line           string
	stdin          io.Reader
	stdout, stderr io.Writer

	// signals gives the names of the signals the client sends.
	signals <-chan string

	// stop is closed when the test ends.
	stop <-chan struct{}

	// exit tells the client the program's exit status, before the end of its output.
	exit func(status uint32)
}

// shell runs p's line with this machine's sh, as sshd does with the user's shell, and returns its exit status. A signal
// goes to the whole process group. As with sshd, the end of the session doesn't end the program, but no program outlives
// the test.
func shell(p program) int {
	cmd := exec.Command("sh", "-c", p.line)
	cmd.Stdout, cmd.Stderr = p.stdout, p.stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	// Wait would wait for a client that never ends the input, were it given as cmd.Stdin.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		panic(err)
	}

	if err = cmd.Start(); err != nil {
		panic(err)
	}

	go func() {
		_, _ = io.Copy(stdin, p.stdin)
		_ = stdin.Close()
	}()

	exited := make(chan struct{})
	defer close(exited)

	go func() {
		for {
			select {
			case name := <-p.signals:
				if name == string(ssh.SIGTERM) {
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
				}
			case <-p.stop:
				// A program that's forking as the group is signalled can escape, so it's signalled until none is left.
				for {
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)

					select {
					case <-exited:
						return
					case <-time.After(10 * time.Millisecond):
					}
				}
			case <-exited:
				return
			}
		}
	}()

	_ = cmd.Wait()

	return cmd.ProcessState.ExitCode()
}

// serverOptions says how a server behaves from the start.
type serverOptions struct {
	// hostKeys are the server's host keys and certificates, one per type. None means one Ed25519 key.
	hostKeys []ssh.Signer

	// users are the keys the server accepts. None means one of the server's own, which server.spec authenticates with.
	users []ssh.PublicKey

	// hosts are the addresses only the server resolves, each with the address it really dials.
	hosts map[string]string

	// run runs a command and returns its exit status, or -1 to end the session without one. Nil means shell.
	run func(p program) int

	// keepaliveDelay is how long the server takes over each keepalive.
	keepaliveDelay time.Duration

	// passwordsOnly makes the server take passwords and no keys.
	passwordsOnly bool

	// silent makes the server accept connections and never say anything.
	silent bool

	// refuse lists the steps the server refuses, until the test allows them.
	refuse []string
}

// server is an SSH server on 127.0.0.1 that a test can stall, drop or silence at any point.
type server struct {
	options serverOptions
	config  *ssh.ServerConfig
	addr    string

	// user is the key the server accepts when it was given none.
	user crypto.PrivateKey

	// answers is shut to stop the server answering at all, and keepalives to hold back keepalive answers.
	answers, keepalives *gate

	// steps holds a gate per step, shut to make the server never answer it.
	steps map[string]*gate

	stop chan struct{}
	wg   sync.WaitGroup

	mu       sync.Mutex
	conns    map[net.Conn]struct{}
	accepted int
	seen     map[string]int
	dropAt   string
	offered  []string
	attempts []string
	sessions int

	// behind holds what a client sent after its latest request to start a command, while the server hasn't answered it.
	behind <-chan *ssh.Request
}

// startServer starts a server that stops when the test ends.
func startServer(t testing.TB, o serverOptions) *server {
	t.Helper()

	if len(o.hostKeys) == 0 {
		o.hostKeys = []ssh.Signer{newKey(t, ssh.KeyAlgoED25519)}
	}

	user := newPrivateKey(t, ssh.KeyAlgoED25519)

	if len(o.users) == 0 {
		o.users = []ssh.PublicKey{signer(t, user).PublicKey()}
	}

	if o.run == nil {
		o.run = shell
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	s := &server{
		options:    o,
		addr:       listener.Addr().String(),
		user:       user,
		answers:    newGate(),
		keepalives: newGate(),
		steps:      map[string]*gate{stepSession: newGate(), stepExec: newGate(), stepForward: newGate()},
		stop:       make(chan struct{}),
		conns:      map[net.Conn]struct{}{},
		seen:       map[string]int{},
	}

	s.config = &ssh.ServerConfig{
		PublicKeyCallback: s.checkUser,
		AuthLogCallback: func(_ ssh.ConnMetadata, method string, _ error) {
			s.mu.Lock()
			defer s.mu.Unlock()

			s.attempts = append(s.attempts, method)
		},
	}

	if o.passwordsOnly {
		s.config.PublicKeyCallback = nil
		s.config.PasswordCallback = func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
			return nil, errors.New("wrong password")
		}
	}

	for _, key := range o.hostKeys {
		s.config.AddHostKey(key)
	}

	s.wg.Go(func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}

			s.wg.Go(func() { s.serve(conn) })
		}
	})

	t.Cleanup(func() {
		s.answers.open()
		s.keepalives.open()

		for _, g := range s.steps {
			g.open()
		}

		_ = listener.Close()

		close(s.stop)
		s.drop()
		s.wg.Wait()
	})

	return s
}

// checkUser accepts the keys the server was given, and records every key offered.
func (s *server) checkUser(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.offered = append(s.offered, ssh.FingerprintSHA256(key))

	for _, user := range s.options.users {
		if bytes.Equal(user.Marshal(), key.Marshal()) {
			return &ssh.Permissions{}, nil
		}
	}

	return nil, errors.New("unknown key")
}

// serve serves one connection until it ends.
func (s *server) serve(conn net.Conn) {
	s.mu.Lock()
	s.accepted++
	s.conns[conn] = struct{}{}
	s.mu.Unlock()

	defer func() {
		_ = conn.Close()

		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
	}()

	if s.options.silent {
		_, _ = io.Copy(io.Discard, conn)

		return
	}

	_, channels, requests, err := ssh.NewServerConn(&gatedConn{Conn: conn, gate: s.answers}, s.config)
	if err != nil {
		return
	}

	s.wg.Go(func() {
		for req := range requests {
			s.reach(req.Type, conn)
			s.keepalives.pass()
			time.Sleep(s.options.keepaliveDelay)

			// How servers answer a request they don't know.
			_ = req.Reply(false, nil)
		}
	})

	for ch := range channels {
		s.wg.Go(func() {
			if !s.reach(ch.ChannelType(), conn) {
				_ = ch.Reject(ssh.Prohibited, "not allowed here")

				return
			}

			switch ch.ChannelType() {
			case stepSession:
				s.session(ch, conn)
			case stepForward:
				s.forward(ch)
			default:
				_ = ch.Reject(ssh.UnknownChannelType, "unknown")
			}
		})
	}
}

// reach records that a client reached step, drops the connection there if the test asked for it, waits while the step
// is stalled and reports whether the server allows it.
func (s *server) reach(step string, conn net.Conn) bool {
	s.mu.Lock()
	s.seen[step]++
	drop := s.dropAt == step
	s.mu.Unlock()

	if drop {
		hangUp(conn)
	}

	if g := s.steps[step]; g != nil {
		g.pass()
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	return !slices.Contains(s.options.refuse, step)
}

// allow stops the server refusing anything.
func (s *server) allow() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.options.refuse = nil
}

// session runs one command, as sshd does: the session ends with the program, not before, and a signal that comes before
// the program has started is lost.
func (s *server) session(newChannel ssh.NewChannel, conn net.Conn) {
	ch, requests, err := newChannel.Accept()
	if err != nil {
		return
	}

	s.mu.Lock()
	s.sessions++
	s.mu.Unlock()

	var running sync.WaitGroup

	signals := make(chan string, 16)

	for req := range requests {
		switch req.Type {
		case stepExec:
			var msg struct{ Command string }

			s.mu.Lock()
			s.behind = requests
			s.mu.Unlock()

			allowed := s.reach(stepExec, conn)

			for len(requests) > 0 {
				<-requests
			}

			if !allowed || ssh.Unmarshal(req.Payload, &msg) != nil {
				_ = req.Reply(false, nil)

				continue
			}

			_ = req.Reply(true, nil)

			exit := func(status uint32) {
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
			}

			running.Go(func() {
				status := s.options.run(program{
					line: msg.Command, stdin: ch, stdout: ch, stderr: ch.Stderr(),
					signals: signals, stop: s.stop, exit: exit,
				})

				if status >= 0 {
					exit(uint32(status))
				}

				_ = ch.Close()
			})
		case "signal":
			var msg struct{ Name string }

			_ = ssh.Unmarshal(req.Payload, &msg)

			signals <- msg.Name
		default:
			_ = req.Reply(false, nil)
		}
	}

	running.Wait()

	_ = ch.Close()

	s.mu.Lock()
	s.sessions--
	s.mu.Unlock()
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

	if target, ok := s.options.hosts[addr]; ok {
		addr = target
	}

	target, err := net.Dial("tcp", addr)
	if err != nil {
		_ = newChannel.Reject(ssh.ConnectionFailed, "connect failed")

		return
	}
	defer target.Close()

	ch, requests, err := newChannel.Accept()
	if err != nil {
		return
	}

	var copies sync.WaitGroup

	delivered := make(chan struct{})

	go func() {
		ssh.DiscardRequests(requests)

		// The client has closed the connection, both ways, and as with sshd what it sent before that still arrives.
		<-delivered

		_ = target.Close()
	}()

	// Each direction ends by itself, as with sshd.
	copies.Go(func() {
		defer close(delivered)

		_, _ = io.Copy(target, ch)

		if tcp, ok := target.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
	})
	copies.Go(func() {
		_, _ = io.Copy(ch, target)
		_ = ch.CloseWrite()
	})
	copies.Wait()

	_ = ch.Close()
}

// spec returns a Spec that connects to the server: its address, its own user's key and its host keys. Certificates
// aren't listed.
func (s *server) spec(t testing.TB) sshclient.Spec {
	t.Helper()

	var lines []string

	for _, key := range s.options.hostKeys {
		if _, isCert := key.PublicKey().(*ssh.Certificate); !isCert {
			lines = append(lines, hostLine(s.addr, key))
		}
	}

	return sshclient.Spec{Config: sshclient.Config{
		Addrs:          []string{s.addr},
		User:           "deploy",
		Key:            configvalue.Literal(encode(t, s.user, "")),
		KnownHostsFile: knownHosts(t, lines...),
	}}
}

// specKnowing returns the server's spec with a known hosts file of lines instead.
func (s *server) specKnowing(t testing.TB, lines ...string) sshclient.Spec {
	t.Helper()

	spec := s.spec(t)
	spec.Config.KnownHostsFile = knownHosts(t, lines...)

	return spec
}

// connect connects with spec, and closes the client when the test ends.
func connect(t *testing.T, spec sshclient.Spec, opts ...sshclient.Option) *sshclient.Client {
	t.Helper()

	client, err := sshclient.NewProvider(sshclient.ProviderParams{})(t.Context(), spec, opts...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	return client
}

// refuse connects with spec and returns the error, failing the test when there's none.
func refuse(t *testing.T, spec sshclient.Spec, opts ...sshclient.Option) error {
	t.Helper()

	client, err := sshclient.NewProvider(sshclient.ProviderParams{})(t.Context(), spec, opts...)
	require.Error(t, err)
	require.Nil(t, client)

	return err
}

// requireOnly requires that err matches, of sentinels, want alone, or none when want is nil.
func requireOnly(t *testing.T, err, want error, sentinels []error) {
	t.Helper()
	require.Error(t, err)

	for _, sentinel := range sentinels {
		require.Equal(t, errors.Is(want, sentinel), errors.Is(err, sentinel), "%v, for %v", sentinel, err)
	}
}

// drop closes every connection, as a server that dies does.
func (s *server) drop() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for conn := range s.conns {
		hangUp(conn)
	}
}

// hangUp closes conn and tells the other side at once. Closing it alone tells nobody while a program the tests are
// starting still has a copy of it, which on a busy machine can be for seconds.
func hangUp(conn net.Conn) {
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.CloseWrite()
	}

	_ = conn.Close()
}

// dropAtStep makes the server drop a connection that reaches step.
func (s *server) dropAtStep(step string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.dropAt = step
}

// reached returns how many times clients reached step.
func (s *server) reached(step string) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.seen[step]
}

// awaitStep waits until clients reached step n times.
func (s *server) awaitStep(t *testing.T, step string, n int) {
	t.Helper()

	require.Eventually(t, func() bool { return s.reached(step) >= n }, eventually, poll, "%s reached %d times", step, n)
}

// connections returns how many connections the server accepted, and how many are still open.
func (s *server) connections() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.accepted, len(s.conns)
}

// overtaken reports whether a client sent anything after a request to start a command the server hasn't answered yet.
func (s *server) overtaken() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.behind) > 0
}

// openSessions returns how many sessions the server holds.
func (s *server) openSessions() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.sessions
}

// authentication returns the methods clients attempted, and the fingerprints of the keys they offered, in order.
func (s *server) authentication() ([]string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.attempts), slices.Clone(s.offered)
}

// agentOptions says how an agent misbehaves. The zero value answers everything.
type agentOptions struct {
	// stall reports whether the agent never answers an operation, "list" or "sign", on the conn-th connection to it,
	// counted from 1.
	stall func(conn int, op string) bool

	// broken are keys the agent lists and can't sign with, as one on a token that's been unplugged.
	broken []crypto.PrivateKey
}

// startAgent serves the keys on a Unix socket until the test ends, and returns its path. The broken ones come first.
func startAgent(t *testing.T, o agentOptions, keys ...crypto.PrivateKey) string {
	t.Helper()

	keyring := agent.NewKeyring()

	var broken []ssh.PublicKey

	for _, key := range o.broken {
		broken = append(broken, signer(t, key).PublicKey())
	}

	for _, key := range slices.Concat(o.broken, keys) {
		require.NoError(t, keyring.Add(agent.AddedKey{PrivateKey: key}))
	}

	// A test's own directory can be too long for a socket's path, whose limit is about 100 bytes.
	dir, err := os.MkdirTemp("", "ssh") //nolint:usetesting // See above.
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	path := filepath.Join(dir, "agent.sock")

	listener, err := net.Listen("unix", path)
	require.NoError(t, err)

	done := make(chan struct{})

	var wg sync.WaitGroup

	wg.Go(func() {
		for n := 1; ; n++ {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}

			wg.Go(func() {
				defer conn.Close()

				keys, _ := keyring.(agent.ExtendedAgent)

				_ = agent.ServeAgent(&faultyAgent{
					ExtendedAgent: keys,
					broken:        broken,
					stall: func(op string) {
						if o.stall != nil && o.stall(n, op) {
							<-done
						}
					},
				}, conn)
			})
		}
	})

	t.Cleanup(func() {
		close(done)

		_ = listener.Close()
	})

	return path
}

// faultyAgent is an agent that calls stall before it answers, and can't sign with its broken keys.
type faultyAgent struct {
	agent.ExtendedAgent

	stall  func(op string)
	broken []ssh.PublicKey
}

// List lists the agent's keys.
func (a *faultyAgent) List() ([]*agent.Key, error) {
	a.stall("list")

	return a.ExtendedAgent.List()
}

// Sign signs data with key.
func (a *faultyAgent) Sign(key ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	return a.SignWithFlags(key, data, 0)
}

// SignWithFlags signs data with key, as flags say.
func (a *faultyAgent) SignWithFlags(
	key ssh.PublicKey,
	data []byte,
	flags agent.SignatureFlags,
) (*ssh.Signature, error) {
	a.stall("sign")

	for _, broken := range a.broken {
		if bytes.Equal(broken.Marshal(), key.Marshal()) {
			return nil, errors.New("token not present")
		}
	}

	return a.ExtendedAgent.SignWithFlags(key, data, flags)
}

// newPrivateKey returns a new private key of the type an SSH key algorithm names.
func newPrivateKey(t testing.TB, algorithm string) crypto.PrivateKey {
	t.Helper()

	switch algorithm {
	case ssh.KeyAlgoED25519:
		_, key, err := ed25519.GenerateKey(rand.Reader)
		require.NoError(t, err)

		return key
	case ssh.KeyAlgoECDSA256:
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)

		return key
	case ssh.KeyAlgoRSA:
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		require.NoError(t, err)

		return key
	default:
		require.FailNow(t, "no such key type: "+algorithm)

		return nil
	}
}

// newKey returns a signer for a new key of the type an SSH key algorithm names.
func newKey(t testing.TB, algorithm string) ssh.Signer {
	t.Helper()

	return signer(t, newPrivateKey(t, algorithm))
}

// signer returns a signer for key.
func signer(t testing.TB, key crypto.PrivateKey) ssh.Signer {
	t.Helper()

	s, err := ssh.NewSignerFromKey(key)
	require.NoError(t, err)

	return s
}

// signsOnlyWith returns key limited to one signature algorithm.
func signsOnlyWith(t *testing.T, key ssh.Signer, algorithm string) ssh.Signer {
	t.Helper()

	s, ok := key.(ssh.AlgorithmSigner)
	require.True(t, ok)

	limited, err := ssh.NewSignerWithAlgorithms(s, []string{algorithm})
	require.NoError(t, err)

	return limited
}

// certify returns host with a certificate for 127.0.0.1 signed by authority, changed by edit first when it's given.
func certify(t *testing.T, host, authority ssh.Signer, edit func(cert *ssh.Certificate)) ssh.Signer {
	t.Helper()

	cert := &ssh.Certificate{
		Key:             host.PublicKey(),
		CertType:        ssh.HostCert,
		ValidPrincipals: []string{"127.0.0.1"},
		ValidBefore:     ssh.CertTimeInfinity,
	}

	if edit != nil {
		edit(cert)
	}

	require.NoError(t, cert.SignCert(rand.Reader, authority))

	s, err := ssh.NewCertSigner(cert, host)
	require.NoError(t, err)

	return s
}

// encode returns key as an OpenSSH private key file, encrypted when there's a passphrase.
func encode(t testing.TB, key crypto.PrivateKey, passphrase string) []byte {
	t.Helper()

	var (
		block *pem.Block
		err   error
	)

	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(key, "")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(key, "", []byte(passphrase))
	}

	require.NoError(t, err)

	return pem.EncodeToMemory(block)
}

// writeFile writes contents to a new file and returns its path.
func writeFile(t testing.TB, name, contents string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))

	return path
}

// knownHosts writes a known hosts file of lines and returns its path.
func knownHosts(t testing.TB, lines ...string) string {
	t.Helper()

	return writeFile(t, "known_hosts", strings.Join(lines, "\n")+"\n")
}

// hostLine returns the known hosts line listing key for addr.
func hostLine(addr string, key ssh.Signer) string {
	return knownhosts.Line([]string{addr}, key.PublicKey())
}

// markedLine returns a known hosts line for hosts, as knownhosts matches them, with a marker such as @cert-authority.
func markedLine(marker, hosts string, key ssh.Signer) string {
	return marker + " " + hosts + " " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey())))
}

// refusingAddr returns a 127.0.0.1 address that resets every connection for the whole test. Holding the port means no
// other socket can take it while the test runs.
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

// syncBuffer is a bytes.Buffer safe for concurrent use.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p.
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

// String returns what was written so far.
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// Len returns how much was written so far.
func (b *syncBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Len()
}

// logs keeps the records written to its logger.
type logs struct {
	syncBuffer
}

// logger returns a logger that writes every record to l.
func (l *logs) logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// records returns the records written so far.
func (l *logs) records(t *testing.T) []map[string]any {
	t.Helper()

	var records []map[string]any

	for line := range strings.Lines(l.String()) {
		var record map[string]any

		require.NoError(t, json.Unmarshal([]byte(line), &record))

		records = append(records, record)
	}

	return records
}

// goroutines counts the goroutines that work started, whatever else the test binary runs at the same time.
type goroutines struct {
	label string
}

// track runs work and returns a count of the goroutines it left, which carry a label they pass on.
func track(t *testing.T, work func()) goroutines {
	t.Helper()

	g := goroutines{label: t.Name()}
	g.add(work)

	return g
}

// add runs work, and counts the goroutines it leaves too.
func (g goroutines) add(work func()) {
	pprof.Do(context.Background(), pprof.Labels("sshclient", g.label), func(context.Context) { work() })
}

// goroutineCount matches the first line of a goroutine profile's entry: how many goroutines share its stack.
var goroutineCount = regexp.MustCompile(`(?m)^(\d+) @ `)

// left returns how many of the goroutines are still running, and their stacks.
func (g goroutines) left() (int, string) {
	var profile strings.Builder

	if err := pprof.Lookup("goroutine").WriteTo(&profile, 1); err != nil {
		panic(err)
	}

	total := 0

	var stacks strings.Builder

	for entry := range strings.SplitSeq(profile.String(), "\n\n") {
		if !strings.Contains(entry, fmt.Sprintf("%q:%q", "sshclient", g.label)) {
			continue
		}

		n, err := strconv.Atoi(goroutineCount.FindStringSubmatch(entry)[1])
		if err != nil {
			panic(err)
		}

		total += n

		stacks.WriteString(entry + "\n\n")
	}

	return total, stacks.String()
}

// requireNone waits until every one of the goroutines has ended.
func (g goroutines) requireNone(t *testing.T) {
	t.Helper()

	for deadline := time.Now().Add(eventually); ; time.Sleep(poll) {
		n, stacks := g.left()

		if n == 0 {
			return
		}

		if time.Now().After(deadline) {
			require.FailNow(t, "goroutines left behind", stacks)
		}
	}
}

func TestTheTestServerAndAgentServeAPlainClient(t *testing.T) {
	t.Parallel()

	key := newPrivateKey(t, ssh.KeyAlgoED25519)
	s := startServer(t, serverOptions{users: []ssh.PublicKey{signer(t, key).PublicKey()}})

	socket, err := net.Dial("unix", startAgent(t, agentOptions{}, key))
	require.NoError(t, err)

	var client *ssh.Client

	tracked := track(t, func() {
		client, err = ssh.Dial("tcp", s.addr, &ssh.ClientConfig{
			User:            "deploy",
			Auth:            []ssh.AuthMethod{ssh.PublicKeysCallback(agent.NewClient(socket).Signers)},
			HostKeyCallback: ssh.FixedHostKey(s.options.hostKeys[0].PublicKey()),
		})
	})

	require.NoError(t, err)

	n, _ := tracked.left()
	assert.Positive(t, n, "the client's goroutines are counted")

	session, err := client.NewSession()
	require.NoError(t, err)

	session.Stdin = strings.NewReader("hello")

	out, err := session.Output("cat; echo ' world'")
	require.NoError(t, err)
	assert.Equal(t, "hello world\n", string(out))

	require.NoError(t, client.Close())
	require.NoError(t, socket.Close())
	tracked.requireNone(t)

	require.Eventually(t, func() bool {
		_, open := s.connections()

		return open == 0 && s.openSessions() == 0
	}, eventually, poll)
}
