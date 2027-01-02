package sshfilesystem_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/ssh/sshfilesystem"
)

// text returns n bytes that tell where they are.
func text(n int) string {
	var b strings.Builder

	for i := 0; b.Len() < n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}

	return b.String()[:n]
}

// openFile opens the named file, and closes it when the test ends.
func openFile(t *testing.T, files afero.Fs, name string, flag int) afero.File {
	t.Helper()

	file, err := files.OpenFile(name, flag, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close() })

	return file
}

// after returns what answers the first n requests of kind and does a with the next.
func after(n int, kind byte, a answer) func(p packet) answer {
	var seen atomic.Int64

	return func(p packet) answer {
		if p.kind() == kind && seen.Add(1) > int64(n) {
			return a
		}

		return serve
	}
}

func TestALossDuringACallOnAFile(t *testing.T) {
	t.Parallel()

	contents := text(200_000)

	type use struct {
		kind byte
		flag int
		call func(file afero.File) error
	}

	part := make([]byte, 10)

	for name, tc := range map[string]use{
		"Read":   {fxRead, os.O_RDONLY, func(file afero.File) error { return second(file.Read(part)) }},
		"ReadAt": {fxRead, os.O_RDONLY, func(file afero.File) error { return second(file.ReadAt(part, 5)) }},
		"copying from it": {
			fxRead, os.O_RDONLY,
			func(file afero.File) error { return second(io.Copy(io.Discard, file)) },
		},
		"reading all of it": {
			fxRead, os.O_RDONLY,
			func(file afero.File) error { return second(io.ReadAll(file)) },
		},
		"Seek": {
			fxFstat, os.O_RDONLY,
			func(file afero.File) error { return second(file.Seek(0, io.SeekEnd)) },
		},
		"Stat":        {fxFstat, os.O_RDONLY, func(file afero.File) error { return second(file.Stat()) }},
		"Write":       {fxWrite, os.O_RDWR, func(file afero.File) error { return second(file.Write(part)) }},
		"WriteString": {fxWrite, os.O_RDWR, func(file afero.File) error { return second(file.WriteString("x")) }},
		"WriteAt":     {fxWrite, os.O_RDWR, func(file afero.File) error { return second(file.WriteAt(part, 5)) }},
		"copying to it": {
			fxWrite, os.O_RDWR,
			func(file afero.File) error { return second(io.Copy(file, strings.NewReader(contents))) },
		},
		"appending": {
			fxFstat, os.O_WRONLY | os.O_APPEND,
			func(file afero.File) error { return second(file.Write(part)) },
		},
		"Truncate": {fxFsetstat, os.O_RDWR, func(file afero.File) error { return file.Truncate(5) }},
		"Close":    {fxClose, os.O_RDONLY, func(file afero.File) error { return file.Close() }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := startServer(t)
			s.put(t, "a.txt", contents)

			files, _ := over(t, s)
			file, other := openFile(t, files, "a.txt", tc.flag), openFile(t, files, "a.txt", os.O_RDWR)

			s.when(tc.kind, endConnection)
			requireLost(t, tc.call(file))

			// Whoever had a file open hears of it at its next use, whatever that is.
			requireLost(t, second(other.ReadAt(part, 0)))
			requireLost(t, second(other.Write(part)))
			requireLost(t, second(other.Seek(1, io.SeekStart)))
			requireLost(t, other.Close())

			s.on(func(packet) answer { return serve })

			got, err := afero.ReadFile(files, "a.txt")
			require.NoError(t, err, "the disk's next call connects again")
			assert.Len(t, got, len(contents))
			assert.Equal(t, 2, s.seen())
		})
	}
}

func TestALossDuringAListing(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "")

	files, _ := over(t, s)

	dir, err := files.Open(".")
	require.NoError(t, err)

	s.when(fxReaddir, endConnection)
	requireLost(t, second(dir.Readdirnames(1)))
	requireLost(t, second(dir.Stat()))
	require.NoError(t, dir.Close())
}

func TestACopyCutInHalfFails(t *testing.T) {
	t.Parallel()

	contents := text(1 << 20)

	s := startServer(t)
	s.put(t, "down", contents)

	files, _ := over(t, s)
	down := openFile(t, files, "down", os.O_RDONLY)

	s.on(after(16, fxRead, endConnection))

	var got bytes.Buffer

	n, err := io.Copy(&got, down)
	requireLost(t, err)
	assert.Less(t, n, int64(len(contents)))
	assert.True(t, strings.HasPrefix(contents, got.String()))

	s.on(func(packet) answer { return serve })

	up := openFile(t, files, "up", os.O_WRONLY|os.O_CREATE)

	s.on(after(16, fxWrite, endConnection))

	n, err = io.Copy(up, strings.NewReader(contents))
	requireLost(t, err)
	assert.EqualValues(t, 16*32<<10, n)
}

// breakable is a connection whose writes fail with an error of its own once it's broken, and whose reads wait for ever.
type breakable struct {
	net.Conn

	broken *atomic.Bool
}

// errBroken is a socket's own error.
var errBroken = errors.New("write tcp: broken pipe")

// Write writes b, unless the connection is broken.
func (c breakable) Write(b []byte) (int, error) {
	if c.broken.Load() {
		return 0, errBroken
	}

	return c.Conn.Write(b)
}

func TestASendThatMeetsTheLossFirst(t *testing.T) {
	t.Parallel()

	s := startServer(t)

	var broken atomic.Bool

	d, err := sshfilesystem.New("uploads", s.config(t), sshfilesystem.Settings{}, sshfilesystem.Params{
		Provider: through(func(conn net.Conn) net.Conn { return breakable{Conn: conn, broken: &broken} }),
	})
	require.NoError(t, err)

	files := open(t, d)
	up := openFile(t, files, "up", os.O_WRONLY|os.O_CREATE)

	require.NoError(t, second(up.WriteString("first")))
	broken.Store(true)

	// The copy itself fails, and not only closing the file.
	n, err := io.Copy(up, strings.NewReader(text(100_000)))
	requireLost(t, err)
	assert.Zero(t, n)

	broken.Store(false)

	_, err = files.Stat("up")
	require.NoError(t, err)
	assert.Equal(t, 2, s.seen())
}

func TestAnEndJustBeforeALossIsAnEnd(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")

	files, _ := over(t, s)
	file := openFile(t, files, "a.txt", os.O_RDONLY)

	// The third request would be the first after the file's end.
	s.on(after(2, fxRead, endConnection))

	got, err := io.ReadAll(file)
	require.NoError(t, err)
	assert.Equal(t, "alpha", string(got))
	requireLost(t, second(file.Read(make([]byte, 1))))
}

// failing is a reader and a writer that fails with err once it has passed on left bytes.
type failing struct {
	left int
	err  error
}

// Read gives zeros until it fails.
func (f *failing) Read(b []byte) (int, error) { return f.pass(b) }

// Write takes what it's given until it fails.
func (f *failing) Write(b []byte) (int, error) { return f.pass(b) }

func (f *failing) pass(b []byte) (int, error) {
	n := min(len(b), f.left)
	f.left -= n

	if f.left == 0 {
		return n, f.err
	}

	return n, nil
}

func TestTheOtherSideOfACopyFails(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "down", text(200_000))

	files, _ := over(t, s)

	for _, cause := range []error{
		errors.New("no space left"),
		fmt.Errorf("the request was cut off: %w", io.EOF),
		io.ErrUnexpectedEOF,
	} {
		up, down := openFile(t, files, "up", os.O_WRONLY|os.O_CREATE), openFile(t, files, "down", os.O_RDONLY)

		n, err := io.Copy(up, &failing{left: 50_000, err: cause})
		assert.Equal(t, cause, err, "as it is")
		assert.EqualValues(t, 50_000, n)

		n, err = io.Copy(&failing{left: 50_000, err: cause}, down)
		assert.Equal(t, cause, err, "as it is")
		assert.EqualValues(t, 50_000, n)
	}

	assert.Equal(t, 1, s.seen(), "the connection stays")
}

func TestTheCallersMistakesLeaveTheConnection(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")

	files, _ := over(t, s)
	file, closed := openFile(t, files, "a.txt", os.O_RDWR), openFile(t, files, "a.txt", os.O_RDWR)
	require.NoError(t, closed.Close())

	part := make([]byte, 1)

	for what, tc := range map[string]struct {
		call func() error
		is   error
	}{
		"closing twice":       {closed.Close, fs.ErrClosed},
		"reading closed":      {func() error { return second(closed.Read(part)) }, fs.ErrClosed},
		"reading closed at":   {func() error { return second(closed.ReadAt(part, 0)) }, fs.ErrClosed},
		"writing closed":      {func() error { return second(closed.Write(part)) }, fs.ErrClosed},
		"moving closed":       {func() error { return second(closed.Seek(0, io.SeekStart)) }, fs.ErrClosed},
		"copying closed":      {func() error { return second(io.Copy(io.Discard, closed)) }, fs.ErrClosed},
		"describing closed":   {func() error { return second(closed.Stat()) }, fs.ErrClosed},
		"cutting closed":      {func() error { return closed.Truncate(0) }, fs.ErrClosed},
		"syncing closed":      {closed.Sync, fs.ErrClosed},
		"before the start":    {func() error { return second(file.Seek(-1, io.SeekStart)) }, fs.ErrInvalid},
		"from nowhere":        {func() error { return second(file.Seek(0, 3)) }, fs.ErrInvalid},
		"at a bad offset":     {func() error { return second(file.ReadAt(part, -1)) }, fs.ErrInvalid},
		"writing at one":      {func() error { return second(file.WriteAt(part, -1)) }, fs.ErrInvalid},
		"to less than none":   {func() error { return file.Truncate(-1) }, fs.ErrInvalid},
		"syncing":             {file.Sync, errors.ErrUnsupported},
		"making one's parent": {func() error { return files.MkdirAll("a.txt", 0o700) }, nil},
	} {
		err := tc.call()
		require.Error(t, err, what)
		require.NotErrorIs(t, err, sshfilesystem.ErrConnectionLost, what)
		require.NotErrorIs(t, err, io.EOF, what)

		if tc.is != nil {
			require.ErrorIs(t, err, tc.is, what)
		}
	}

	_, err := files.Stat("a.txt")
	require.NoError(t, err)
	assert.Equal(t, 1, s.seen(), "the connection stays")
}

func TestAServerThatLeavesAppendingToTheClient(t *testing.T) {
	t.Parallel()

	s := startServer(t) // It ignores the request to append, and writes where it's told.
	s.put(t, "log", "first,")

	files, _ := over(t, s)
	one, two := openFile(t, files, "log", os.O_WRONLY|os.O_APPEND), openFile(t, files, "log", os.O_RDWR|os.O_APPEND)

	require.NoError(t, second(one.WriteString("one,")))
	require.NoError(t, second(io.Copy(two, strings.NewReader("two,"))))
	require.NoError(t, second(one.Write([]byte("three"))))
	assert.Equal(t, "first,one,two,three", s.held(t, "log"))
}

func TestAFileStaysOnceItsNameIsGone(t *testing.T) {
	t.Parallel()

	contents := text(300_000)

	s := startServer(t)
	s.put(t, "a.txt", contents)

	files, _ := over(t, s)
	file := openFile(t, files, "a.txt", os.O_RDONLY)
	require.NoError(t, os.Remove(filepath.Join(s.root, "a.txt")))

	var got strings.Builder

	_, err := io.Copy(&got, file)
	require.NoError(t, err)
	assert.Equal(t, contents, got.String())

	info, err := file.Stat()
	require.NoError(t, err)
	assert.EqualValues(t, len(contents), info.Size())

	end, err := file.Seek(0, io.SeekEnd)
	require.NoError(t, err)
	assert.EqualValues(t, len(contents), end)
}

// small is a reader that gives a few KiB at a time, as a request's body does.
type small struct{ r io.Reader }

// Read gives the next part.
func (s small) Read(b []byte) (int, error) { return s.r.Read(b[:min(len(b), 4<<10)]) }

func TestAnUploadInSmallPartsIsSentInLargeOnes(t *testing.T) {
	t.Parallel()

	contents := text(1 << 20)

	s := startServer(t)
	files, _ := over(t, s)
	file := openFile(t, files, "up", os.O_WRONLY|os.O_CREATE)

	n, err := io.Copy(file, small{strings.NewReader(contents)})
	require.NoError(t, err)
	assert.EqualValues(t, len(contents), n)
	assert.Len(t, s.sent(fxWrite), 32)
	assert.Equal(t, contents, s.held(t, "up"))
}

func TestACopyOfAFileThatGrowsLeavesNothingOut(t *testing.T) {
	t.Parallel()

	contents := text(300_000)

	// It grows once the copy has this much: before its end has been read ahead, once it has, and as it's reached.
	for after, want := range map[int][]int{1: {300_000}, 100_000: {150_000}, 150_000: {150_000, 300_000}} {
		file, s := reading(t, contents[:150_000], os.O_RDONLY)

		var (
			got     strings.Builder
			growing sync.Once
		)

		_, err := io.Copy(writing(func(b []byte) (int, error) {
			n, err := got.Write(b)

			if got.Len() >= after {
				growing.Do(func() { s.put(t, "a.txt", contents) })
			}

			return n, err
		}), file)
		require.NoError(t, err)
		assert.True(t, strings.HasPrefix(contents, got.String()), "a part was left out")
		assert.Contains(t, want, got.Len(), after)
	}
}

// writing is a writer that calls itself with what it's given.
type writing func(b []byte) (int, error)

// Write calls w.
func (w writing) Write(b []byte) (int, error) { return w(b) }

// requireEnds requires that call returns, which something that waits for itself never does.
func requireEnds(t *testing.T, what string, call func()) {
	t.Helper()

	ended := make(chan struct{})

	go func() {
		defer close(ended)

		call()
	}()

	select {
	case <-ended:
	case <-time.After(eventually):
		require.Fail(t, "it never ends", what)
	}
}

func TestAFileCanBeUsedWhileItsCopied(t *testing.T) {
	t.Parallel()

	contents := text(200_000)

	for what, use := range map[string]func(file afero.File) error{
		"Stat":     func(file afero.File) error { return second(file.Stat()) },
		"ReadAt":   func(file afero.File) error { return second(file.ReadAt(make([]byte, 10), 5)) },
		"WriteAt":  func(file afero.File) error { return second(file.WriteAt([]byte(contents[:10]), 0)) },
		"Truncate": func(file afero.File) error { return file.Truncate(int64(len(contents))) },
		"Seek":     func(file afero.File) error { return second(file.Seek(0, io.SeekCurrent)) },
	} {
		file, _ := reading(t, contents, os.O_RDWR)

		var got strings.Builder

		requireEnds(t, what, func() {
			_, err := io.Copy(writing(func(b []byte) (int, error) {
				if err := use(file); err != nil {
					return 0, err
				}

				return got.Write(b)
			}), file)
			assert.NoError(t, err, what)
		})
		assert.Equal(t, contents, got.String(), what)
	}
}

func TestAFileIsCopiedWithinItself(t *testing.T) {
	t.Parallel()

	contents := text(200_000)
	file, s := reading(t, contents, os.O_RDWR)

	require.NoError(t, second(file.Seek(50_000, io.SeekStart)))

	var (
		n   int64
		err error
	)

	requireEnds(
		t,
		"moving the rest of a file to its start",
		func() { n, err = io.Copy(io.NewOffsetWriter(file, 0), file) },
	)
	require.NoError(t, err)
	assert.EqualValues(t, 150_000, n)
	require.NoError(t, file.Truncate(150_000))
	assert.Equal(t, contents[50_000:], s.held(t, "a.txt"))
}

func TestAFileClosesWhileACopyWaitsToWrite(t *testing.T) {
	t.Parallel()

	file, _ := reading(t, text(200_000), os.O_RDONLY)
	from, to := io.Pipe()
	copied := make(chan error, 1)

	go func() { copied <- second(io.Copy(to, file)) }()

	require.NoError(t, second(io.ReadFull(from, make([]byte, 10))))
	requireEnds(t, "closing it", func() { assert.NoError(t, file.Close()) })

	// Once its writer takes some again, the copy finds the file closed.
	go func() { _, _ = io.Copy(io.Discard, from) }()

	require.ErrorIs(t, <-copied, fs.ErrClosed)
	require.NoError(t, to.Close())
}

func TestACopyFromAServerThatAnswersLess(t *testing.T) {
	t.Parallel()

	contents := text(4 << 20)
	file, s := reading(t, contents, os.O_RDONLY)
	s.set(func(s *server) { s.most = 16 << 10 })

	var got strings.Builder

	require.NoError(t, second(io.Copy(&got, file)))
	assert.True(t, contents == got.String(), "a part was left out") //nolint:testifylint // It would print 4 MiB.
	assert.LessOrEqual(t, s.asked(), 3*len(contents))
}

func TestAskingForNothingFindsAFileClosedOrLost(t *testing.T) {
	t.Parallel()

	calls := map[string]func(file afero.File) error{
		"Read":            func(file afero.File) error { return second(file.Read(nil)) },
		"ReadAt":          func(file afero.File) error { return second(file.ReadAt(nil, 0)) },
		"Write":           func(file afero.File) error { return second(file.Write(nil)) },
		"WriteString":     func(file afero.File) error { return second(file.WriteString("")) },
		"WriteAt":         func(file afero.File) error { return second(file.WriteAt(nil, 0)) },
		"copying nothing": func(file afero.File) error { return second(io.Copy(file, small{strings.NewReader("")})) },
		"Seek":            func(file afero.File) error { return second(file.Seek(0, io.SeekCurrent)) },
	}

	s := startServer(t)
	s.put(t, "a.txt", "alpha")

	files, _ := over(t, s)
	lost, closed := openFile(t, files, "a.txt", os.O_RDWR), openFile(t, files, "a.txt", os.O_RDWR)

	for what, call := range calls {
		require.NoError(t, call(closed), what)
	}

	require.NoError(t, closed.Close())
	s.restart()
	require.Eventually(t, func() bool { return calls["Seek"](lost) != nil }, eventually, poll)

	for what, call := range calls {
		requireLost(t, call(lost))
		require.ErrorIs(t, call(closed), fs.ErrClosed, what)
	}

	// Nothing is taken from what would have been copied.
	source := strings.NewReader("more")
	requireLost(t, second(io.Copy(lost, small{source})))
	require.ErrorIs(t, second(io.Copy(closed, small{source})), fs.ErrClosed)
	assert.Equal(t, 4, source.Len())

	// A file that was opened for something else says so, unless it's closed.
	toRead := openFile(t, files, "a.txt", os.O_RDONLY)
	require.ErrorIs(t, calls["Write"](toRead), syscall.EBADF)
	require.ErrorIs(t, calls["copying nothing"](toRead), syscall.EBADF)
	require.ErrorIs(t, toRead.Truncate(0), syscall.EBADF)
	require.NoError(t, toRead.Close())
	require.ErrorIs(t, calls["Write"](toRead), fs.ErrClosed)
	require.ErrorIs(t, toRead.Truncate(0), fs.ErrClosed)
}

func TestWhatArrivedBeforeALossIsGivenFirst(t *testing.T) {
	t.Parallel()

	contents := text(100_000)

	s := startServer(t)
	s.put(t, "long", contents)
	s.put(t, "short", contents[:1000])

	files, _ := over(t, s)
	long, short := openFile(t, files, "long", os.O_RDONLY), openFile(t, files, "short", os.O_RDONLY)

	requireReads(t, long, contents[:10])
	requireReads(t, short, contents[:10])
	s.restart()
	require.Eventually(t, func() bool { return second(long.Seek(0, io.SeekCurrent)) != nil }, eventually, poll)

	require.NoError(t, second(long.Read(nil)), "there's more to come")
	requireReads(t, long, contents[10:32<<10])
	requireLost(t, second(long.Read(nil)))
	requireLost(t, second(long.Read(make([]byte, 10))))

	got, err := io.ReadAll(short)
	require.NoError(t, err, "its end had arrived as well")
	assert.Equal(t, contents[10:1000], string(got))
}

func TestAnAnswerWithNeitherDataNorAnErrorFailsTheRead(t *testing.T) {
	t.Parallel()

	contents := text(1 << 20)

	// Each returns what it got of the file, and the error that ended it.
	for what, read := range map[string]func(file afero.File) ([]byte, error){
		"Read in small parts": func(file afero.File) ([]byte, error) {
			return io.ReadAll(small{file})
		},
		"Read in one": func(file afero.File) ([]byte, error) {
			got := make([]byte, len(contents))
			n, err := io.ReadFull(file, got)

			return got[:n], err
		},
		"ReadAt in small parts": func(file afero.File) ([]byte, error) {
			return io.ReadAll(small{io.NewSectionReader(file, 0, int64(len(contents)))})
		},
		"ReadAt in one": func(file afero.File) ([]byte, error) {
			got := make([]byte, len(contents))
			n, err := file.ReadAt(got, 0)

			return got[:n], err
		},
		"io.Copy": func(file afero.File) ([]byte, error) {
			var got bytes.Buffer

			_, err := io.Copy(writing(got.Write), file)

			return got.Bytes(), err
		},
	} {
		// It answers so from the start, as some servers do for a file that's open to write as well, or from a part on.
		for _, from := range []int{0, 32 << 10, 160 << 10} {
			t.Run(fmt.Sprintf("%s from %d", what, from), func(t *testing.T) {
				t.Parallel()

				file, s := reading(t, contents, os.O_RDWR)
				defer s.stop() // A read that never ends would have the file never close.

				s.on(func(p packet) answer {
					if p.kind() == fxRead && int(p.offset()) >= from {
						return agree
					}

					return serve
				})

				var (
					got []byte
					err error
				)

				requireEnds(t, what, func() { got, err = read(file) })
				require.ErrorContains(t, err, "read a.txt: the server answered with no data")
				require.NotErrorIs(t, err, io.EOF)
				require.NotErrorIs(t, err, io.ErrUnexpectedEOF)
				require.NotErrorIs(t, err, sshfilesystem.ErrConnectionLost)

				// What came before is given first, which is more than that when a request began before it.
				assert.GreaterOrEqual(t, len(got), from)
				assert.Less(t, len(got), from+min(from, 32<<10)+1)
				assert.True(t, strings.HasPrefix(contents, string(got)))

				require.NoError(t, second(file.Stat()), "the connection stays")
				assert.Equal(t, 1, s.seen())
			})
		}
	}
}

func TestAPartThatLooksUnreadIsReadAgain(t *testing.T) {
	t.Parallel()

	// Each part starts with what the driver marks the ones with that haven't come.
	contents := strings.Repeat(
		sshfilesystem.Unread+text(32<<10-len(sshfilesystem.Unread)),
		5,
	) + sshfilesystem.Unread[:3]
	file, _ := reading(t, contents, os.O_RDONLY)

	got := make([]byte, len(contents)+100)
	n, err := file.ReadAt(got, 0)
	require.Equal(t, io.EOF, err)
	assert.Equal(t, contents, string(got[:n]))

	all, err := io.ReadAll(file)
	require.NoError(t, err)
	assert.Equal(t, contents, string(all))
}

func TestEveryUseOfALostFileSaysSo(t *testing.T) {
	t.Parallel()

	part := make([]byte, 10)

	uses := map[string]func(file afero.File) error{
		"Read":              func(file afero.File) error { return second(file.Read(part)) },
		"ReadAt":            func(file afero.File) error { return second(file.ReadAt(part, 0)) },
		"ReadAt before it":  func(file afero.File) error { return second(file.ReadAt(part, -1)) },
		"Write":             func(file afero.File) error { return second(file.Write(part)) },
		"WriteString":       func(file afero.File) error { return second(file.WriteString("x")) },
		"WriteAt":           func(file afero.File) error { return second(file.WriteAt(part, 0)) },
		"WriteAt before it": func(file afero.File) error { return second(file.WriteAt(part, -1)) },
		"copying to it":     func(file afero.File) error { return second(io.Copy(file, strings.NewReader("x"))) },
		"copying from it":   func(file afero.File) error { return second(io.Copy(io.Discard, file)) },
		"Seek":              func(file afero.File) error { return second(file.Seek(0, io.SeekStart)) },
		"Seek to its end":   func(file afero.File) error { return second(file.Seek(0, io.SeekEnd)) },
		"Seek before it":    func(file afero.File) error { return second(file.Seek(-1, io.SeekStart)) },
		"Stat":              func(file afero.File) error { return second(file.Stat()) },
		"Truncate":          func(file afero.File) error { return file.Truncate(1) },
		"Truncate to less":  func(file afero.File) error { return file.Truncate(-1) },
		"Sync":              func(file afero.File) error { return file.Sync() },
		"Readdir":           func(file afero.File) error { return second(file.Readdir(1)) },
		"Readdirnames":      func(file afero.File) error { return second(file.Readdirnames(1)) },
	}

	for _, claims := range [][]string{nil, {fsync}} {
		s := startServer(t)
		s.set(func(s *server) { s.claims = claims })
		s.put(t, "a.txt", "alpha")

		files, _ := over(t, s)
		lost := map[string]afero.File{"as a directory": openFile(t, files, ".", os.O_RDONLY)}

		for how, flag := range map[string]int{
			"to read": os.O_RDONLY, "to write": os.O_WRONLY, "to do both": os.O_RDWR, "to append": os.O_WRONLY | os.O_APPEND,
		} {
			lost[how] = openFile(t, files, "a.txt", flag)
		}

		s.restart()
		require.Eventually(t, func() bool { return uses["Seek"](lost["to read"]) != nil }, eventually, poll)

		for how, file := range lost {
			for what, use := range uses {
				err := use(file)
				require.ErrorIs(t, err, sshfilesystem.ErrConnectionLost, "%s, opened %s, with %v", what, how, claims)
				require.NotErrorIs(t, err, io.EOF)
			}

			_ = file.Close()

			for what, use := range uses {
				require.ErrorIs(t, use(file), fs.ErrClosed, "%s, opened %s, once closed", what, how)
			}
		}
	}
}
