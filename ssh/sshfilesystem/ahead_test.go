package sshfilesystem_test

import (
	"archive/tar"
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
	"weak"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/ssh/sshfilesystem"
)

// reading returns a file on a disk over a server of its own, that holds contents.
func reading(t *testing.T, contents string, flag int) (afero.File, *server) {
	t.Helper()

	s := startServer(t)
	s.put(t, "a.txt", contents)

	files, _ := over(t, s)

	return openFile(t, files, "a.txt", flag), s
}

// requireReads requires that the next bytes of file are want.
func requireReads(t *testing.T, file io.Reader, want string) {
	t.Helper()

	got := make([]byte, len(want))

	_, err := io.ReadFull(file, got)
	require.NoError(t, err)
	require.Equal(t, want, string(got))
}

func TestAFileReadsAsIoSays(t *testing.T) {
	t.Parallel()

	for _, size := range []int{0, 1, 3000} {
		file, _ := reading(t, text(size), os.O_RDONLY)
		require.NoError(t, iotest.TestReader(file, []byte(text(size))), size)
	}
}

func TestAChangeIsSeenByTheNextRead(t *testing.T) {
	t.Parallel()

	contents := text(100_000)

	for what, change := range map[string]func(t *testing.T, file afero.File){
		"Write": func(t *testing.T, file afero.File) {
			t.Helper()
			require.NoError(t, second(file.Write([]byte("0123456789"))))
			require.NoError(t, second(file.Seek(10, io.SeekStart)))
		},
		"WriteAt": func(t *testing.T, file afero.File) {
			t.Helper()
			require.NoError(t, second(file.WriteAt([]byte("0123456789"), 10)))
		},
		"a copy": func(t *testing.T, file afero.File) {
			t.Helper()
			require.NoError(t, second(io.Copy(file, strings.NewReader("0123456789"))))
			require.NoError(t, second(file.Seek(10, io.SeekStart)))
		},
	} {
		file, _ := reading(t, contents, os.O_RDWR)

		// Both of what's read in order and by offset go on from here.
		requireReads(t, file, contents[:10])
		require.NoError(t, second(file.ReadAt(make([]byte, 5), 0)))
		require.NoError(t, second(file.ReadAt(make([]byte, 5), 5)))

		change(t, file)

		at := make([]byte, 10)
		require.NoError(t, second(file.ReadAt(at, 10)), what)
		assert.Equal(t, "0123456789", string(at), what)
		requireReads(t, file, "0123456789"+contents[20:30])
	}

	file, _ := reading(t, contents, os.O_RDWR)
	requireReads(t, file, contents[:10])
	require.NoError(t, file.Truncate(15))
	requireReads(t, file, contents[10:15])
	require.Equal(t, io.EOF, second(file.Read(make([]byte, 1))))
}

func TestALossWhileReadingAheadComesAfterWhatArrived(t *testing.T) {
	t.Parallel()

	contents := text(1 << 20)
	file, s := reading(t, contents, os.O_RDONLY)

	// Of the third time it asks, which is for four parts, two arrive.
	s.on(after(5, fxRead, endSession))

	got, err := io.ReadAll(file)
	requireLost(t, err)
	assert.Len(t, got, 5*32<<10)
	assert.True(t, strings.HasPrefix(contents, string(got)))
}

func TestReadsAtOffsetsComeAtOnce(t *testing.T) {
	t.Parallel()

	contents := text(300_000)
	file, _ := reading(t, contents, os.O_RDONLY)

	var running sync.WaitGroup

	errs := make([]error, 10)

	for i := range errs {
		running.Go(func() {
			for at := i * 1000; at < len(contents) && errs[i] == nil; at += 7000 {
				got := make([]byte, min(5000, len(contents)-at))
				_, errs[i] = file.ReadAt(got, int64(at))

				assert.Equal(t, contents[at:at+len(got)], string(got), at)
			}
		})
	}

	running.Wait()
	require.NoError(t, errors.Join(errs...))
}

// asked returns how many bytes the server was asked for.
func (s *server) asked() int {
	all := 0

	for _, p := range s.sent(fxRead) {
		all += p.asked()
	}

	return all
}

func TestScatteredReadsAskForWhatTheyReturn(t *testing.T) {
	t.Parallel()

	contents := text(300_000)
	file, s := reading(t, contents, os.O_RDONLY)

	part := make([]byte, 100)

	for _, at := range []int64{0, 200_000, 50, 120_000, 1000, 299_000} {
		require.NoError(t, second(file.ReadAt(part, at)))
		assert.Equal(t, contents[at:at+100], string(part))
	}

	assert.Equal(t, 600, s.asked())

	// Going on from the last one, it reads ahead.
	require.NoError(t, second(file.ReadAt(part, 299_100)))
	assert.Equal(t, 600+32<<10, s.asked()-s.sent(fxRead)[len(s.sent(fxRead))-1].asked())
}

func TestWhatAFileHoldsIsBounded(t *testing.T) {
	t.Parallel()

	contents := text(8 << 20)
	file, s := reading(t, contents, os.O_RDONLY)

	part, most := make([]byte, 10_000), int64(0)

	for at := 0; at+len(part) <= len(contents); at += len(part) {
		require.NoError(t, second(io.ReadFull(file, part)))
		require.Equal(t, contents[at:at+len(part)], string(part), at)
		require.NoError(t, second(file.ReadAt(part, int64(at))))
		require.Equal(t, contents[at:at+len(part)], string(part), at)

		most = max(most, sshfilesystem.Holds(file))
	}

	assert.LessOrEqual(t, most, int64(1<<20))
	assert.GreaterOrEqual(t, most, int64(900<<10))
	t.Logf("asked for %d KiB of %d", s.asked()>>10, 2*len(contents)>>10)
	assert.Less(t, s.asked(), 2*len(contents)+2<<20, "neither throws away what the other had")
	require.NoError(t, file.Close())
	assert.Zero(t, sshfilesystem.Holds(file))
}

func TestWhatGivesWayIsReadAgain(t *testing.T) {
	t.Parallel()

	contents := text(1536 << 10)

	// Both hold what's left of the file, with its end, when the other needs the room.
	for what, ways := range map[string]func(file afero.File) (io.Reader, io.Reader){
		"reads":   func(file afero.File) (io.Reader, io.Reader) { return file, io.NewSectionReader(file, 0, 1<<30) },
		"offsets": func(file afero.File) (io.Reader, io.Reader) { return io.NewSectionReader(file, 0, 1<<30), file },
	} {
		file, s := reading(t, contents, os.O_RDONLY)
		first, other := ways(file)

		for at := 0; at < 1000<<10; at += 1 << 10 {
			requireReads(t, first, contents[at:at+1<<10])
		}

		for at := 0; at < 800<<10; at += 1 << 10 {
			requireReads(t, other, contents[at:at+1<<10])
			require.LessOrEqual(t, sshfilesystem.Holds(file), int64(1<<20), what)
		}

		// Half of what the file may hold was kept.
		s.forget()
		requireReads(t, first, contents[1000<<10:1500<<10])
		assert.Empty(t, s.sent(fxRead), what)

		for from, r := range map[int]io.Reader{1500 << 10: first, 800 << 10: other} {
			got, err := io.ReadAll(r)
			require.NoError(t, err, what)
			assert.True(t, contents[from:] == string(got), what) //nolint:testifylint // It would print a MiB.
		}

		assert.Zero(t, sshfilesystem.Holds(file), what)
	}
}

func TestNothingIsHeldOnceAFileHasEnded(t *testing.T) {
	t.Parallel()

	// inParts reads r in parts of size bytes, and what's left at last in large ones, until it ends.
	inParts := func(r io.Reader, size, length int) error {
		for range length / size {
			if _, err := io.ReadFull(r, make([]byte, size)); err != nil {
				return err
			}
		}

		for {
			if _, err := r.Read(make([]byte, 1<<20)); err != nil {
				return err
			}
		}
	}

	// The first two end where what was read ahead does, so only the next read finds the end.
	for _, length := range []int{32 << 10, 96 << 10, 200_000} {
		for _, size := range []int{1000, 40_000, length} {
			file, _ := reading(t, text(length), os.O_RDONLY)
			require.Equal(t, io.EOF, inParts(file, size, length))
			assert.Zero(t, sshfilesystem.Holds(file), "%d bytes in parts of %d", length, size)

			file, _ = reading(t, text(length), os.O_RDONLY)
			require.Equal(t, io.EOF, inParts(io.NewSectionReader(file, 0, 1<<30), size, length))
			assert.Zero(t, sshfilesystem.Holds(file), "%d bytes at offsets in parts of %d", length, size)
		}

		file, _ := reading(t, text(length), os.O_RDONLY)
		require.NoError(t, second(io.Copy(io.Discard, file)))
		assert.Zero(t, sshfilesystem.Holds(file), "%d bytes copied", length)
	}
}

func TestNothingIsHeldOnceAFileIsReadToItsLength(t *testing.T) {
	t.Parallel()

	contents := text(3 << 20)
	length := int64(len(contents))

	reads := func(file afero.File) error { return second(file.Read(make([]byte, 1))) }
	readsAt := func(file afero.File) error { return second(file.ReadAt(make([]byte, 1), length)) }

	// None of them asks for anything past the last byte once it has that, and next finds the end.
	for what, tc := range map[string]struct{ read, next func(file afero.File) error }{
		"io.CopyN": {func(file afero.File) error { return second(io.CopyN(io.Discard, file, length)) }, reads},
		"io.SectionReader": {func(file afero.File) error {
			return second(io.Copy(io.Discard, io.NewSectionReader(file, 0, length)))
		}, readsAt},
		"http.ServeContent": {func(file afero.File) error {
			http.ServeContent(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), "a.bin", time.Time{}, file)

			return nil
		}, reads},
		"small parts": {func(file afero.File) error {
			for range length >> 10 {
				if err := second(io.ReadFull(file, make([]byte, 1<<10))); err != nil {
					return err
				}
			}

			return nil
		}, reads},
		"a seek to its end": {func(file afero.File) error {
			return errors.Join(second(io.CopyN(io.Discard, file, length-10)), second(file.Seek(10, io.SeekCurrent)))
		}, reads},
		"small parts and one for more": {func(file afero.File) error {
			for range 32 {
				if err := second(io.ReadFull(file, make([]byte, 1<<10))); err != nil {
					return err
				}
			}

			return second(file.Read(make([]byte, length)))
		}, reads},
	} {
		file, s := reading(t, contents, os.O_RDONLY)
		require.NoError(t, tc.read(file), what)

		assert.Zero(t, sshfilesystem.Holds(file), what)
		s.forget()
		assert.Equal(t, io.EOF, tc.next(file), what)
		assert.Empty(t, s.sent(fxRead), what)
	}
}

func TestALargeReadAsksForNoMoreAtOnceThanAFileMayHold(t *testing.T) {
	t.Parallel()

	file, s := reading(t, text(4<<20), os.O_RDONLY)
	s.when(fxRead, stall)

	done := make(chan error, 1)

	go func() { done <- second(file.Read(make([]byte, 4<<20))) }()

	require.Eventually(t, func() bool { return s.asked() >= 1<<20 }, eventually, poll)
	s.restart()
	requireLost(t, <-done)
	assert.Equal(t, 1<<20, s.asked())
}

func TestASeekForwardKeepsWhatWasReadAhead(t *testing.T) {
	t.Parallel()

	contents := text(200_000)

	// Each starts with 10 bytes read, and the rest of the first 32 KiB held.
	for what, tc := range map[string]struct {
		use  func(file afero.File) error
		from int
		more int // how many times it has to ask for the next 10 bytes
	}{
		"to where it is": {func(afero.File) error { return nil }, 10, 0},
		"within it":      {func(afero.File) error { return nil }, 5000, 0},
		"to its last":    {func(afero.File) error { return nil }, 32<<10 - 10, 0},
		"to its end":     {func(afero.File) error { return nil }, 32 << 10, 2},
		"past it":        {func(afero.File) error { return nil }, 32<<10 + 1, 1},
		"back":           {func(afero.File) error { return nil }, 0, 1},
		"before a write": {func(file afero.File) error {
			return second(file.WriteAt([]byte(contents[5000:5010]), 5000))
		}, 5000, 1},
		"before a truncation": {func(file afero.File) error { return file.Truncate(6000) }, 5000, 2},
	} {
		file, s := reading(t, contents, os.O_RDWR)
		requireReads(t, file, contents[:10])
		s.forget()

		at, err := file.Seek(int64(tc.from-10), io.SeekCurrent)
		require.NoError(t, err, what)
		assert.EqualValues(t, tc.from, at, what)
		require.NoError(t, tc.use(file), what)
		requireReads(t, file, contents[tc.from:tc.from+10])
		assert.Len(t, s.sent(fxRead), tc.more, what)
	}

	// What was written since is what it gives.
	file, _ := reading(t, contents, os.O_RDWR)
	requireReads(t, file, contents[:10])
	require.NoError(t, second(file.Seek(5000, io.SeekStart)))
	require.NoError(t, second(file.WriteAt([]byte("0123456789"), 5000)))
	requireReads(t, file, "0123456789"+contents[5010:5020])

	// The end that came with what it held comes after the rest of it.
	short, s := reading(t, contents[:1000], os.O_RDONLY)
	requireReads(t, short, contents[:10])
	s.forget()
	require.NoError(t, second(short.Seek(990, io.SeekStart)))

	got, err := io.ReadAll(short)
	require.NoError(t, err)
	assert.Equal(t, contents[990:1000], string(got))
}

// archive returns a tar file of size bytes, of entries of 1 KiB.
func archive(t *testing.T, size int) string {
	t.Helper()

	var b strings.Builder

	w := tar.NewWriter(&b)

	for range size/1536 - 2 {
		require.NoError(t, w.WriteHeader(&tar.Header{Name: "entry", Size: 1024, Mode: 0o600}))
		require.NoError(t, second(w.Write(make([]byte, 1024))))
	}

	require.NoError(t, w.Close())

	return b.String() + strings.Repeat("\x00", size-b.Len())
}

// link is how long a message takes each way to the servers that are far away.
const link = 10 * time.Millisecond

func TestADownloadOverASlowLink(t *testing.T) {
	t.Parallel()

	contents := text(8 << 20)
	file, s := reading(t, contents, os.O_RDONLY)
	s.set(func(s *server) { s.lag = link })

	var got strings.Builder

	began := time.Now()
	_, err := io.Copy(&got, file)
	took := time.Since(began)

	require.NoError(t, err)
	assert.Less(t, took, time.Second)
	t.Logf("took %s, in %d requests", took, len(s.sent(fxRead)))
	assert.Equal(t, len(contents), got.Len())
}

func TestAnyWayOfReadingOverASlowLink(t *testing.T) {
	t.Parallel()

	line := strings.Repeat("x", 1023) + "\n"
	lines, quoted := strings.Repeat(line, 1024), `"`+strings.Repeat("x", 1<<20-2)+`"`
	plain := struct{ io.Writer }{io.Discard} // It has no quicker way of its own.

	for name, tc := range map[string]struct {
		contents string
		read     func(file afero.File) (int64, error)
	}{
		"io.ReadAll": {lines, func(file afero.File) (int64, error) {
			b, err := io.ReadAll(file)

			return int64(len(b)), err
		}},
		"io.CopyN":     {lines, func(file afero.File) (int64, error) { return io.CopyN(plain, file, 1<<20) }},
		"io.TeeReader": {lines, func(file afero.File) (int64, error) { return io.Copy(plain, io.TeeReader(file, plain)) }},
		"io.SectionReader": {lines, func(file afero.File) (int64, error) {
			return io.Copy(plain, io.NewSectionReader(file, 0, 1<<20))
		}},
		"bufio.Scanner": {lines, func(file afero.File) (int64, error) {
			scanned, n := bufio.NewScanner(file), int64(0)

			for scanned.Scan() {
				n += int64(len(scanned.Bytes())) + 1
			}

			return n, scanned.Err()
		}},
		"json.Decoder": {quoted, func(file afero.File) (int64, error) {
			var s string

			err := json.NewDecoder(file).Decode(&s)

			return int64(len(s)) + 2, err
		}},
		"listing a tar.Reader": {archive(t, 1<<20), func(file afero.File) (int64, error) {
			for entries := tar.NewReader(file); ; {
				if _, err := entries.Next(); err == io.EOF {
					return file.Seek(0, io.SeekEnd)
				} else if err != nil {
					return 0, err
				}
			}
		}},
		"http.ServeContent": {lines, func(file afero.File) (int64, error) {
			w := httptest.NewRecorder()
			http.ServeContent(w, httptest.NewRequest(http.MethodGet, "/", nil), "a.bin", time.Time{}, file)

			return int64(w.Body.Len()), nil
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			file, s := reading(t, tc.contents, os.O_RDONLY)
			s.set(func(s *server) { s.lag = link })

			began := time.Now()
			n, err := tc.read(file)
			took := time.Since(began)

			require.NoError(t, err)
			assert.EqualValues(t, 1<<20, n)
			assert.Less(t, took, 500*time.Millisecond)
			t.Logf("took %s, in %d requests", took, len(s.sent(fxRead)))
		})
	}
}

// scan reads the first n lines of r, each of 1 KiB, and returns how many it got.
func scan(r io.Reader, n int) (int, error) {
	lines, got := bufio.NewScanner(r), 0

	for got < n && lines.Scan() {
		got++
	}

	return got, lines.Err()
}

func TestOneWayOfReadingMakesRoomForTheOther(t *testing.T) {
	t.Parallel()

	lines := strings.Repeat(strings.Repeat("x", 1023)+"\n", 4<<10)

	for what, ways := range map[string]func(file afero.File) (io.Reader, io.Reader){
		"reads after offsets": func(file afero.File) (io.Reader, io.Reader) { return io.NewSectionReader(file, 0, 3<<20), file },
		"offsets after reads": func(file afero.File) (io.Reader, io.Reader) {
			return io.LimitReader(file, 3<<20), io.NewSectionReader(file, 0, 1<<30)
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			file, s := reading(t, lines, os.O_RDONLY)
			first, then := ways(file)

			require.NoError(t, second(io.Copy(io.Discard, first)))
			s.set(func(s *server) { s.lag = link })

			began := time.Now()
			n, err := scan(then, 1<<10)
			took := time.Since(began)

			require.NoError(t, err)
			assert.Equal(t, 1<<10, n)
			assert.Less(t, took, 500*time.Millisecond)
			assert.LessOrEqual(t, sshfilesystem.Holds(file), int64(1<<20))
			t.Logf("took %s", took)
		})
	}
}

func TestBothWaysOfReadingAtOnceAskForEnough(t *testing.T) {
	t.Parallel()

	file, s := reading(t, strings.Repeat(strings.Repeat("x", 1023)+"\n", 8<<10), os.O_RDONLY)
	s.set(func(s *server) { s.lag = link })

	// The first has all the room as the other one starts.
	const from = 3 << 20

	section := io.NewSectionReader(file, 0, 1<<30)
	require.NoError(t, second(scan(section, from>>10)))
	s.forget()

	// most is how many requests were on the way at once, for the part before from and for the one after it.
	var most [2]int

	s.on(func(p packet) answer {
		if p.kind() != fxRead {
			return serve
		}

		s.set(func(s *server) {
			var now [2]int

			for _, offset := range s.unanswered {
				now[min(offset/from, 1)]++
			}

			most[0], most[1] = max(most[0], now[0]), max(most[1], now[1])
		})

		return serve
	})

	var (
		running sync.WaitGroup
		errs    [2]error
	)

	for i, r := range []io.Reader{file, section} {
		running.Go(func() { errs[i] = second(scan(r, 2<<10)) })
	}

	running.Wait()
	require.NoError(t, errors.Join(errs[:]...))

	// Each would have one at a time if it were held to what it starts with.
	s.set(func(*server) {
		assert.Greater(t, most[0], 4)
		assert.Greater(t, most[1], 4)
	})

	// Starting a scanner over reads another part where the last one left off.
	for _, p := range s.sent(fxRead) {
		assert.GreaterOrEqual(t, p.asked(), 32<<10)
	}
}

func TestWhatIsntHeldIsntKeptInMemory(t *testing.T) {
	t.Parallel()

	const length = 3<<20 + 512

	file, s := reading(t, text(length), os.O_RDONLY)
	section := io.NewSectionReader(file, 0, 1<<30)

	// Every buffer the file has had, held or not.
	buffers := map[weak.Pointer[byte]]int64{}

	read := func(r io.Reader, n int) {
		for range n >> 10 {
			require.NoError(t, second(io.ReadFull(r, make([]byte, 1<<10))))
			maps.Copy(buffers, sshfilesystem.Buffers(file))
		}
	}

	kept := func() int64 {
		runtime.GC()

		size := int64(0)

		for buffer, n := range buffers {
			if buffer.Value() != nil {
				size += n
			}
		}

		return size
	}

	requireCounted := func(what string) {
		require.Eventually(t, func() bool { return kept() == sshfilesystem.Holds(file) }, eventually, poll, what)
	}

	read(file, 2<<20)
	require.Positive(t, sshfilesystem.Holds(file))
	requireCounted("as it goes on")

	read(section, 1<<20)
	requireCounted("once one way has made room for the other")

	read(file, 1<<20)
	read(section, 2<<20)
	require.NoError(t, second(io.ReadFull(file, make([]byte, 512))))
	require.NoError(t, second(io.ReadFull(section, make([]byte, 512))))
	require.Zero(t, sshfilesystem.Holds(file))
	requireCounted("read to its length, and open")

	require.NoError(t, second(file.Seek(0, io.SeekStart)))
	read(file, 100<<10)
	require.NoError(t, second(file.Seek(0, io.SeekStart)))
	requireCounted("once it's elsewhere")

	// It waits for more than it had room for, and nothing is left of the room it had.
	read(file, 32<<10)
	require.Len(t, sshfilesystem.Buffers(file), 1)
	s.forget()
	s.when(fxRead, stall)

	done := make(chan error, 1)

	go func() { done <- second(file.Read(make([]byte, 1))) }()

	assert.Eventually(t, func() bool { return s.asked() == 64<<10 }, eventually, poll)
	assert.Eventually(t, func() bool { return kept() == 0 }, eventually, poll, "while it waits")
	s.restart() // Until then it waits, whatever was found.
	requireLost(t, <-done)
}

func TestASlowLinkKeepsItsConnection(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("reads for 6 seconds")
	}

	for _, tc := range []struct{ rate, files int }{{200 << 10, 1}, {500 << 10, 1}, {500 << 10, 4}} {
		t.Run(fmt.Sprintf("%d KiB a second with %d files", tc.rate>>10, tc.files), func(t *testing.T) {
			t.Parallel()

			s := startServer(t)
			s.put(t, "a.txt", strings.Repeat("x", 20<<20))

			d, err := sshfilesystem.New("uploads", s.config(t), sshfilesystem.Settings{
				KeepAliveInterval: time.Second,
			}, sshfilesystem.Params{Provider: through(func(conn net.Conn) net.Conn { return slow{Conn: conn, rate: tc.rate} })})
			require.NoError(t, err)

			files := open(t, d)

			var (
				running sync.WaitGroup
				read    atomic.Int64
				errs    = make([]error, tc.files)
				end     = time.Now().Add(6 * time.Second)
			)

			for i := range errs {
				file := openFile(t, files, "a.txt", os.O_RDONLY)

				running.Go(func() {
					for b := make([]byte, 32<<10); errs[i] == nil && time.Now().Before(end); {
						var n int

						n, errs[i] = file.Read(b)
						read.Add(int64(n))
					}
				})
			}

			running.Wait()
			require.NoError(t, errors.Join(errs...))
			assert.Equal(t, 1, s.seen())
			t.Logf("read %d KiB a second", read.Load()>>10/6)
		})
	}
}

func TestWhatsAskedForGoesByHowLongItTakes(t *testing.T) {
	t.Parallel()

	for what, reader := range map[string]func(file afero.File) io.Reader{
		"Read":   func(file afero.File) io.Reader { return file },
		"ReadAt": func(file afero.File) io.Reader { return io.NewSectionReader(file, 0, 1<<30) },
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()

			s := startServer(t)
			s.put(t, "a.txt", text(4<<20))

			// An answer that takes longer than half a second is slow.
			files := open(t, build(t, s.config(t), sshfilesystem.Settings{
				KeepAliveInterval: 2 * time.Second,
			}, &logs{}))
			r := reader(openFile(t, files, "a.txt", os.O_RDONLY))

			// The first read at an offset asks for no more than it's given, and the next one goes on from there.
			if what == "ReadAt" {
				require.NoError(t, second(io.ReadFull(r, make([]byte, 1<<10))))
			}

			for _, stage := range []struct {
				lag  time.Duration
				asks []int // in KiB, one after another
			}{
				{0, []int{32, 64, 128}},
				{300 * time.Millisecond, []int{256, 128, 64, 32, 32}},
				{0, []int{32, 64, 128, 256, 512, 992}},
			} {
				s.set(func(s *server) { s.lag = stage.lag })

				for _, want := range stage.asks {
					before := s.asked()

					for s.asked() == before {
						require.NoError(t, second(io.ReadFull(r, make([]byte, 1<<10))))
					}

					require.Equal(t, want, (s.asked()-before)>>10)
				}
			}
		})
	}
}
