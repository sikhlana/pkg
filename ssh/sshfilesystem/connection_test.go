package sshfilesystem_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/ssh/sshclient"
	"go.saifmahmud.name/pkg/ssh/sshfilesystem"
)

// over returns an open disk in s's root, and what its driver logs.
func over(t *testing.T, s *server) (afero.Fs, *logs) {
	t.Helper()

	l := &logs{}

	return open(t, build(t, s.config(t), sshfilesystem.Settings{}, l)), l
}

// put writes contents to the file name in s's root, without going through a disk.
func (s *server) put(t *testing.T, name, contents string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(s.root, name), []byte(contents), 0o600))
}

// held returns what the file name in s's root holds.
func (s *server) held(t *testing.T, name string) string {
	t.Helper()

	got, err := os.ReadFile(filepath.Join(s.root, name))
	require.NoError(t, err)

	return string(got)
}

// requireLost requires that err says that the connection was lost, and not that something has ended.
func requireLost(t *testing.T, err error) {
	t.Helper()
	require.ErrorIs(t, err, sshfilesystem.ErrConnectionLost)
	require.NotErrorIs(t, err, io.EOF)

	_, isPathError := errors.AsType[*fs.PathError](err)
	assert.True(t, isPathError, "%T", err)
}

// during returns what call returns, which has to wait until release is called, as the server holds a request of kind.
func (s *server) during(t *testing.T, kind byte, call func() error) <-chan error {
	t.Helper()
	s.forget()
	s.when(kind, stall)

	done := make(chan error, 1)

	go func() { done <- call() }()

	require.Eventually(t, func() bool { return len(s.sent(kind)) > 0 }, eventually, poll)

	return done
}

func TestOpenFailsWithoutItsRoot(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	require.NoError(t, os.Remove(s.root))

	left := track(t, func() {
		_, err := build(t, s.config(t), sshfilesystem.Settings{}, &logs{}).Open(t.Context())
		require.ErrorIs(t, err, fs.ErrNotExist)
		require.ErrorContains(t, err, s.root)
	})

	require.NoDirExists(t, s.root, "the root is never created")
	s.requireNoConnections(t)
	left.requireNone(t)

	require.NoError(t, os.WriteFile(s.root, nil, 0o600))

	_, err := build(t, s.config(t), sshfilesystem.Settings{}, &logs{}).Open(t.Context())
	require.ErrorContains(t, err, s.root+": not a directory")
}

func TestOpenTakesARootFromWhereTheUserStarts(t *testing.T) {
	t.Parallel()

	s := startServer(t)

	for root, name := range map[string]string{"./uploads/": "sub/a.txt", ".": "uploads/sub/a.txt"} {
		cfg := s.config(t)
		cfg.Root = root

		files := open(t, build(t, cfg, sshfilesystem.Settings{}, &logs{}))

		require.NoError(t, files.MkdirAll(path.Dir(name), 0o700), root)
		require.NoError(t, afero.WriteFile(files, name, []byte(root), 0o600), root)
		assert.Equal(t, root, s.held(t, "sub/a.txt"))
		require.ErrorIs(t, second(files.Stat(name+"/under/it")), fs.ErrNotExist, root)
		require.NoError(t, files.RemoveAll(path.Dir(name)), root)
	}
}

func TestOpenFailsWithoutAServerItTrusts(t *testing.T) {
	t.Parallel()

	s := startServer(t)

	known := s.config(t)
	s.set(func(s *server) { s.host = newKey(t) })

	_, err := build(t, known, sshfilesystem.Settings{}, &logs{}).Open(t.Context())
	require.ErrorIs(t, err, sshclient.ErrHostKeyChanged)

	s.stop()

	_, err = build(t, s.config(t), sshfilesystem.Settings{}, &logs{}).Open(t.Context())
	require.ErrorContains(t, err, "connecting")
}

func TestOpenFailsWithoutSFTP(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.set(func(s *server) { s.noSFTP = true })

	_, err := build(t, s.config(t), sshfilesystem.Settings{}, &logs{}).Open(t.Context())
	require.ErrorContains(t, err, "starting sftp")
	s.requireNoConnections(t)
}

func TestOpenGivesUpOnAServerThatStopsAnswering(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.when(fxInit, stall)

	short := sshfilesystem.Settings{ConnectTimeout: 300 * time.Millisecond}

	left := track(t, func() {
		_, err := build(t, s.config(t), short, &logs{}).Open(t.Context())
		require.ErrorContains(t, err, "starting sftp: no answer within 300ms")
	})

	s.requireNoConnections(t)
	left.requireNone(t)
}

func TestAnIdleSessionThatEndedIsMadeAgainOnce(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")

	files, l := over(t, s)

	s.set(func(s *server) { s.endSessions() })
	s.requireNoConnections(t) // The SSH connection was up, and has no use without the session.

	// The server is slow to let it in again, so all of them wait for the same attempt.
	s.answers.shut()

	errs := make(chan error, 10)

	for range cap(errs) {
		go func() {
			got, err := afero.ReadFile(files, "a.txt")

			if err == nil && string(got) != "alpha" {
				err = errors.New("other contents: " + string(got))
			}

			errs <- err
		}()
	}

	s.answers.open()

	for range cap(errs) {
		require.NoError(t, <-errs)
	}

	assert.Equal(t, 2, s.seen(), "one connection for all ten, after the first")

	require.Eventually(t, func() bool { return len(l.reconnects(t)) == 1 }, eventually, poll)
	assert.Equal(t, "uploads", l.reconnects(t)[0]["disk"])
	assert.Equal(t, "the server ended the sftp session", l.reconnects(t)[0]["error"])
}

func TestALostConnectionIsMadeAgainByTheNextCall(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")

	files, l := over(t, s)

	for lost := range 3 {
		assert.Equal(t, lost+1, s.seen())

		s.restart()
		s.requireNoConnections(t)
		assert.Equal(t, lost+1, s.seen(), "nothing connects by itself")

		_, err := files.Stat("a.txt")

		// It can be lost for a moment before anything here knows.
		if errors.Is(err, sshfilesystem.ErrConnectionLost) {
			_, err = files.Stat("a.txt")
		}

		require.NoError(t, err)
	}

	require.Eventually(t, func() bool { return len(l.reconnects(t)) == 3 }, eventually, poll)
	assert.Contains(t, l.reconnects(t)[0]["error"], sshclient.ErrConnectionLost.Error())
}

func TestEachCallTriesAServerThatIsDown(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")

	cfg := s.config(t)
	files := open(t, build(t, cfg, sshfilesystem.Settings{}, &logs{}))

	s.stop()
	s.requireNoConnections(t)

	_, err := files.Stat("a.txt")

	if errors.Is(err, sshfilesystem.ErrConnectionLost) {
		_, err = files.Stat("a.txt")
	}

	require.ErrorContains(t, err, "stat a.txt: sftp server out of reach: connecting")
	require.NotErrorIs(t, err, io.EOF)

	s.mu.Lock()
	tried := s.accepted
	s.mu.Unlock()

	_, err = files.Stat("a.txt")
	require.ErrorContains(t, err, "out of reach")

	s.mu.Lock()
	assert.Equal(t, tried+1, s.accepted)
	s.down = false
	s.mu.Unlock()

	_, err = files.Stat("a.txt")
	require.NoError(t, err)

	// A file of the operator's that's gone is no word about one on the disk.
	require.NoError(t, os.Remove(cfg.Client.KnownHostsFile))
	s.restart()
	s.requireNoConnections(t)

	_, err = files.Stat("a.txt")

	if errors.Is(err, sshfilesystem.ErrConnectionLost) {
		_, err = files.Stat("a.txt")
	}

	require.ErrorContains(t, err, "known_hosts")
	require.NotErrorIs(t, err, fs.ErrNotExist)
}

func TestACallUnderWayIsNeverSentAgain(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	files, _ := over(t, s)

	s.when(fxMkdir, endConnection)
	requireLost(t, files.Mkdir("a", 0o755))
	assert.Len(t, s.sent(fxMkdir), 1)

	s.when(fxMkdir, serve)
	require.NoError(t, files.Mkdir("a", 0o755), "the next call connects again")
	assert.Equal(t, 2, s.seen())
}

func TestASilentServerIsCountedAsLost(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")

	l := &logs{}
	files := open(t, build(t, s.config(t), sshfilesystem.Settings{KeepAliveInterval: time.Second}, l))

	file, err := files.Open("a.txt")
	require.NoError(t, err)

	s.answers.shut()

	began := time.Now()
	_, err = file.Read(make([]byte, 5))

	requireLost(t, err)
	assert.Less(t, time.Since(began), 5*time.Second)

	s.answers.open()

	_, err = files.Stat("a.txt")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(l.reconnects(t)) == 1 }, eventually, poll)
	assert.Contains(t, l.reconnects(t)[0]["error"], "no answer to a keepalive within 1s")
}

func TestCloseEndsACallThatIsStuck(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")

	d := build(t, s.config(t), sshfilesystem.Settings{}, &logs{})

	var read <-chan error

	left := track(t, func() {
		files, err := d.Open(t.Context())
		require.NoError(t, err)

		file, err := files.Open("a.txt")
		require.NoError(t, err)

		read = s.during(t, fxRead, func() error {
			_, readErr := file.Read(make([]byte, 5))

			return readErr
		})
	})

	require.NoError(t, d.Close(t.Context()))

	err := <-read
	requireLost(t, err)
	require.ErrorContains(t, err, "the disk has closed")
	s.requireNoConnections(t)
	left.requireNone(t)
}

func TestCloseEndsASilentConnection(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	d := build(t, s.config(t), sshfilesystem.Settings{}, &logs{})

	_, err := d.Open(t.Context())
	require.NoError(t, err)

	s.answers.shut()

	ctx, cancel := context.WithTimeout(t.Context(), eventually)
	defer cancel()

	require.NoError(t, d.Close(ctx))
}

func TestCloseEndsAnAttempt(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	d := build(t, s.config(t), sshfilesystem.Settings{}, &logs{})

	var stat <-chan error

	left := track(t, func() {
		files, err := d.Open(t.Context())
		require.NoError(t, err)

		s.restart()
		s.requireNoConnections(t)

		stat = s.during(t, fxInit, func() error {
			for {
				_, statErr := files.Stat("a.txt")

				// Before it's known here that the connection was lost.
				if !errors.Is(statErr, sshfilesystem.ErrConnectionLost) || len(s.sent(fxInit)) > 0 {
					return statErr
				}
			}
		})

		require.NoError(t, d.Close(t.Context()))

		requireLost(t, <-stat)

		_, err = files.Stat("a.txt")
		requireLost(t, err)
	})

	s.requireNoConnections(t)
	left.requireNone(t)
}

// late is a Provider that calls trying, and then connects whatever its context says, once it may.
func late(trying func(), may <-chan struct{}) sshclient.Provider {
	connect := sshclient.NewProvider(sshclient.ProviderParams{})

	return func(ctx context.Context, spec sshclient.Spec, opts ...sshclient.Option) (*sshclient.Client, error) {
		trying()
		<-may

		return connect(context.WithoutCancel(ctx), spec, opts...)
	}
}

func TestAConnectionThatComesLateIsClosed(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	may := make(chan struct{})
	gaveUp := errors.New("startup took too long")
	ctx, cancel := context.WithCancelCause(t.Context())

	d, err := sshfilesystem.New("uploads", s.config(t), sshfilesystem.Settings{}, sshfilesystem.Params{
		Provider: late(func() { cancel(gaveUp) }, may),
	})
	require.NoError(t, err)

	left := track(t, func() {
		_, openErr := d.Open(ctx)
		require.ErrorIs(t, openErr, context.Canceled)
		require.ErrorIs(t, openErr, gaveUp)
	})

	assert.Zero(t, s.seen())
	close(may)
	require.Eventually(t, func() bool { return s.seen() == 1 }, eventually, poll)
	s.requireNoConnections(t)
	left.requireNone(t)
}

func TestADriverOpensAgainAfterItClosed(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")

	d := build(t, s.config(t), sshfilesystem.Settings{}, &logs{})

	for range 2 {
		files, err := d.Open(t.Context())
		require.NoError(t, err)

		got, err := afero.ReadFile(files, "a.txt")
		require.NoError(t, err)
		assert.Equal(t, "alpha", string(got))
		require.NoError(t, d.Close(t.Context()))
		s.requireNoConnections(t)
	}
}

func TestTwoDisksHaveAConnectionEach(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	over(t, s)
	over(t, s)
	assert.Equal(t, 2, s.seen())
}
