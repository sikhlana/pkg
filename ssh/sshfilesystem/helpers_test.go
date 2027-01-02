package sshfilesystem_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/ssh/sshclient"
	"go.saifmahmud.name/pkg/ssh/sshfilesystem"
)

const (
	// eventually is how long a test waits for something that happens in the background.
	eventually = 30 * time.Second

	// poll is how often it looks.
	poll = 5 * time.Millisecond
)

// The kinds of message the tests tell apart, as the protocol numbers them.
const (
	fxInit     = 1
	fxVersion  = 2
	fxOpen     = 3
	fxClose    = 4
	fxRead     = 5
	fxWrite    = 6
	fxLstat    = 7
	fxFstat    = 8
	fxSetstat  = 9
	fxFsetstat = 10
	fxOpendir  = 11
	fxReaddir  = 12
	fxRemove   = 13
	fxMkdir    = 14
	fxRmdir    = 15
	fxStat     = 17
	fxRename   = 18
	fxReadlink = 19
	fxStatus   = 101
	fxExtended = 200
)

// done is the status of a request that succeeded, denied of one the user isn't allowed, failure the one that says nothing
// more, and exists one that only later versions of the protocol have.
const (
	done    = 0
	denied  = 3
	failure = 4
	exists  = 11
)

// posixRename is OpenSSH's extension for replacing a file by renaming, and fsync the one for syncing a file.
const (
	posixRename = "posix-rename@openssh.com"
	fsync       = "fsync@openssh.com"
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

// packet is an SFTP message without its length: its kind, its ID and the rest.
type packet []byte

// kind returns what the message is.
func (p packet) kind() byte { return p[0] }

// id returns the message's ID, which the first one each side sends has none of.
func (p packet) id() uint32 { return binary.BigEndian.Uint32(p[1:5]) }

// text returns the string the message starts with, after its ID: a name, or the handle of a file.
func (p packet) text() string {
	n := binary.BigEndian.Uint32(p[5:9])

	return string(p[9 : 9+n])
}

// asked returns how many bytes a request to read asks for.
func (p packet) asked() int { return int(binary.BigEndian.Uint32(p[len(p)-4:])) }

// offset returns where a request to read starts.
func (p packet) offset() uint64 { return binary.BigEndian.Uint64(p[len(p)-12:]) }

// status returns the answer to the message that has code and says text, in no language.
func (p packet) status(code uint32, text string) packet {
	b := binary.BigEndian.AppendUint32([]byte{fxStatus}, p.id())
	b = binary.BigEndian.AppendUint32(b, code)
	b = binary.BigEndian.AppendUint32(b, uint32(len(text)))

	return append(append(b, text...), make([]byte, 4)...)
}

// without returns the server's first message with no extension named name.
func (p packet) without(name string) packet {
	kept, rest := slices.Clone(p[:5]), p[5:]

	for len(rest) > 0 {
		size := 4 + int(binary.BigEndian.Uint32(rest))
		named := string(rest[4:size])
		size += 4 + int(binary.BigEndian.Uint32(rest[size:]))

		if named != name {
			kept = append(kept, rest[:size]...)
		}

		rest = rest[size:]
	}

	return kept
}

// with returns the server's first message with the extension named name.
func (p packet) with(name string) packet {
	for _, text := range []string{name, "1"} {
		p = append(binary.BigEndian.AppendUint32(p, uint32(len(text))), text...)
	}

	return p
}

// readPacket returns the next message from r.
func readPacket(r io.Reader) (packet, error) {
	var size [4]byte

	if _, err := io.ReadFull(r, size[:]); err != nil {
		return nil, err
	}

	p := make(packet, binary.BigEndian.Uint32(size[:]))
	_, err := io.ReadFull(r, p)

	return p, err
}

// writePacket writes p to w.
func writePacket(w io.Writer, p packet) error {
	_, err := w.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(p))), p...))

	return err
}

// answer is what the server does with a request.
type answer int

const (
	// serve answers it as the SFTP server under the tests does.
	serve answer = iota

	// stall never answers it.
	stall

	// agree answers that it's done, and does nothing.
	agree

	// deny answers that it isn't allowed, fail that it failed, and failExists that a file is there already.
	deny
	fail
	failExists

	// endSession ends the SFTP session in place of an answer, once every request before it has been answered, and
	// endConnection the whole connection, at once.
	endSession
	endConnection
)

// server is an SSH server on 127.0.0.1 with pkg/sftp's own server behind it, that a test can slow down, stall, silence,
// take down and bring back at the same address.
type server struct {
	addr string
	host key
	user key

	// root is the directory the disks are in, and home the one the server starts a user in, which holds it.
	root, home string

	// answers is shut to silence the server: it accepts connections and says nothing, then or later.
	answers *gate

	wg sync.WaitGroup

	mu     sync.Mutex
	lag    time.Duration // how long each message takes, each way
	lacks  []string      // the extensions it doesn't say it has
	claims []string      // the ones it says it has as well
	most   int           // the most it answers a request to read with, when it isn't 0
	says   string        // the text of its refusals

	// follows is whether it describes what's at a path as what that leads to, when it's asked about a link itself.
	follows func(at string) bool

	noSFTP   bool
	respond  func(p packet) answer
	down     bool
	conns    map[net.Conn]struct{}
	sessions map[ssh.Channel]struct{}
	accepted int
	clients  int
	requests []packet

	// unanswered has where each request to read starts that the server has yet to answer, by its ID.
	unanswered map[uint32]uint64
}

// never, whenThere and always are what a server follows. ProFTPD follows a link whose target is there.
func never(string) bool { return false }

func whenThere(at string) bool {
	_, err := os.Stat(at)

	return err == nil
}

func always(string) bool { return true }

// startServer starts a server that stops when the test ends.
func startServer(t *testing.T) *server {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	home := t.TempDir()
	s := &server{
		addr:     ln.Addr().String(),
		host:     newKey(t),
		user:     newKey(t),
		root:     filepath.Join(home, "uploads"),
		home:     home,
		answers:  newGate(),
		respond:  func(packet) answer { return serve },
		follows:  never,
		conns:    map[net.Conn]struct{}{},
		sessions: map[ssh.Channel]struct{}{},

		unanswered: map[uint32]uint64{},
	}
	require.NoError(t, os.Mkdir(s.root, 0o755))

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

// set changes the server under its lock.
func (s *server) set(change func(s *server)) {
	s.mu.Lock()
	defer s.mu.Unlock()

	change(s)
}

// on has the server do with each request from now on what respond says.
func (s *server) on(respond func(p packet) answer) {
	s.set(func(s *server) { s.respond = respond })
}

// when has the server do a with each request of kind, and serve the others.
func (s *server) when(kind byte, a answer) {
	s.on(func(p packet) answer {
		if p.kind() == kind {
			return a
		}

		return serve
	})
}

// stop takes the server down: it drops every connection, and refuses the next ones until it's back.
func (s *server) stop() {
	s.set(func(s *server) {
		s.down = true

		for conn := range s.conns {
			_ = conn.Close()
		}
	})
}

// restart drops every connection, as a server that restarts does.
func (s *server) restart() {
	s.stop()
	s.set(func(s *server) { s.down = false })
}

// endSessions ends every SFTP session, and leaves the connections up. The lock is held.
func (s *server) endSessions() {
	for channel := range s.sessions {
		_ = channel.Close()
	}
}

// seen returns how many clients the server has let in.
func (s *server) seen() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.clients
}

// connected returns how many connections are open.
func (s *server) connected() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.conns)
}

// requireNoConnections waits until every connection has ended, which the other side does once it knows of a loss.
func (s *server) requireNoConnections(t *testing.T) {
	t.Helper()

	require.Eventually(t, func() bool { return s.connected() == 0 }, eventually, poll, "connections left open")
}

// sent returns the requests of kind the server has had since forget was last called.
func (s *server) sent(kind byte) []packet {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.DeleteFunc(slices.Clone(s.requests), func(p packet) bool { return p.kind() != kind })
}

// forget forgets the requests the server has had.
func (s *server) forget() {
	s.set(func(s *server) { s.requests = nil })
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

	defer s.set(func(s *server) { delete(s.conns, conn) })

	config := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, offered ssh.PublicKey) (*ssh.Permissions, error) {
			if !bytes.Equal(offered.Marshal(), s.user.signer.PublicKey().Marshal()) {
				return nil, errors.New("unknown key")
			}

			return &ssh.Permissions{}, nil
		},

		// It's called before the client is told, so whoever sees a client connected finds it counted.
		AuthLogCallback: func(_ ssh.ConnMetadata, _ string, err error) {
			if err == nil {
				s.set(func(s *server) { s.clients++ })
			}
		},
	}

	s.mu.Lock()
	config.AddHostKey(s.host.signer)
	s.mu.Unlock()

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
		s.wg.Go(func() { s.session(conn, channel) })
	}
}

// session serves one session, which has to ask for SFTP.
func (s *server) session(conn net.Conn, newChannel ssh.NewChannel) {
	channel, requests, err := newChannel.Accept()
	if err != nil {
		return
	}
	defer channel.Close()

	s.mu.Lock()
	refuses := s.noSFTP
	s.sessions[channel] = struct{}{}
	s.mu.Unlock()

	defer s.set(func(s *server) { delete(s.sessions, channel) })

	var relaying sync.WaitGroup

	for req := range requests {
		ok := req.Type == "subsystem" && !refuses
		_ = req.Reply(ok, nil)

		if ok {
			relaying.Go(func() {
				defer channel.Close()

				s.relay(conn, channel)
			})
		}
	}

	relaying.Wait()
}

// relay puts pkg/sftp's server behind channel, with the test's say in between.
func (s *server) relay(conn net.Conn, channel ssh.Channel) {
	near, far := net.Pipe()

	behind, err := sftp.NewServer(near, sftp.WithServerWorkingDirectory(s.home))
	if err != nil {
		panic(err)
	}

	// answering counts the requests that have yet to be answered.
	var running, answering sync.WaitGroup
	defer running.Wait()

	requests, answers := s.newLine(&running, far, func(packet) {}), s.newLine(&running, channel, func(p packet) {
		if p.kind() != fxVersion {
			s.set(func(s *server) { delete(s.unanswered, p.id()) })
		}

		answering.Done()
	})
	defer requests.cut()
	defer answers.cut()
	defer far.Close()

	running.Go(func() { _ = behind.Serve() })
	running.Go(func() {
		defer channel.Close()

		for {
			p, readErr := readPacket(far)
			if readErr != nil {
				return
			}

			if p.kind() == fxVersion {
				p = s.greeting(p)
			}

			answers.put(p)
		}
	})

	refuse := func(code uint32) func(p packet) bool {
		return func(p packet) bool {
			answering.Add(1)
			answers.put(p.status(code, s.refusal()))

			return true
		}
	}

	// Each says whether the session goes on.
	react := map[answer]func(p packet) bool{
		serve: func(p packet) bool {
			answering.Add(1)
			requests.put(p)

			return true
		},
		stall:      func(packet) bool { return true },
		agree:      refuse(done),
		deny:       refuse(denied),
		fail:       refuse(failure),
		failExists: refuse(exists),
		endSession: func(packet) bool {
			answering.Wait()

			return false
		},
		endConnection: func(packet) bool {
			_ = conn.Close()

			return false
		},
	}

	for {
		p, readErr := readPacket(channel)

		if readErr != nil || !react[s.received(p)](p) {
			return
		}
	}
}

// greeting returns p, the first message of the server under the tests, with the extensions this one says it has.
func (s *server) greeting(p packet) packet {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, name := range s.lacks {
		p = p.without(name)
	}

	for _, name := range s.claims {
		p = p.with(name)
	}

	return p
}

// refusal returns what the server says when it refuses.
func (s *server) refusal() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.says
}

// received notes the request p, and returns what the test has the server do with it. It changes p to one for no more than
// the server answers with, and to one that follows a link when the server always does.
func (s *server) received(p packet) answer {
	s.mu.Lock()
	s.requests = append(s.requests, slices.Clone(p))
	respond, most, follows := s.respond, s.most, s.follows

	if p.kind() == fxRead {
		s.unanswered[p.id()] = p.offset()
	}

	s.mu.Unlock()

	if p.kind() == fxLstat && follows(p.text()) {
		p[0] = fxStat
	}

	if p.kind() == fxRead && most > 0 {
		binary.BigEndian.PutUint32(p[len(p)-4:], uint32(min(p.asked(), most)))
	}

	return respond(p)
}

// line carries messages one way, each taking the server's lag however many are on it.
type line struct {
	server *server
	on     chan due
	ended  chan struct{}
}

// due is a message on a line, and when it arrives.
type due struct {
	p    packet
	when time.Time
}

// newLine returns a line to w, which calls arrived after each message, and which running counts until it's cut.
func (s *server) newLine(running *sync.WaitGroup, w io.Writer, arrived func(p packet)) *line {
	l := &line{server: s, on: make(chan due, 1<<12), ended: make(chan struct{})}

	running.Go(func() {
		for {
			select {
			case d := <-l.on:
				time.Sleep(time.Until(d.when))

				_ = writePacket(w, d.p)

				arrived(d.p)
			case <-l.ended:
				return
			}
		}
	})

	return l
}

// put sends p on its way.
func (l *line) put(p packet) {
	l.server.mu.Lock()
	lag := l.server.lag
	l.server.mu.Unlock()

	select {
	case l.on <- due{p: p, when: time.Now().Add(lag)}:
	case <-l.ended:
	}
}

// cut ends the line, with whatever is on it.
func (l *line) cut() {
	close(l.ended)
}

// config returns the config of a disk in the server's root.
func (s *server) config(t *testing.T) sshfilesystem.Config {
	t.Helper()

	return sshfilesystem.Config{
		Root: s.root,
		Client: sshclient.Config{
			Addrs: []string{s.addr},
			User:  "deploy",
			Key:   configvalue.Literal(s.user.pem),
			KnownHostsFile: writeFile(t, "known_hosts",
				knownhosts.Line([]string{s.addr}, s.host.signer.PublicKey())),
		},
	}
}

// linked returns the config of a disk whose root is a symbolic link to the server's.
func (s *server) linked(t *testing.T) sshfilesystem.Config {
	t.Helper()

	cfg := s.config(t)
	cfg.Root = filepath.Join(s.home, "current")
	require.NoError(t, os.Symlink(s.root, cfg.Root))

	return cfg
}

// slow is a connection that takes in no more than rate bytes a second, as over a slow link, whatever is sent.
type slow struct {
	net.Conn

	rate int
}

// Read reads some of what came, and takes as long as the link would.
func (s slow) Read(b []byte) (int, error) {
	n, err := s.Conn.Read(b[:min(len(b), 16<<10)])
	time.Sleep(time.Duration(n) * time.Second / time.Duration(s.rate))

	return n, err
}

// goroutines counts the goroutines that work started, whatever else the test binary runs at the same time.
type goroutines struct{ label string }

// track runs work, and returns a count of the goroutines it left, which carry a label they pass on.
func track(t *testing.T, work func()) goroutines {
	t.Helper()

	pprof.Do(t.Context(), pprof.Labels("sshfilesystem", t.Name()), func(context.Context) { work() })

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

	label := fmt.Sprintf("%q:%q", "sshfilesystem", g.label)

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

		if record[slog.MessageKey] == "sftp connection made again" {
			found = append(found, record)
		}
	}

	return found
}
