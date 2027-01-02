package filesystem_test

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/fstest"
	"testing/iotest"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/filesystem"
)

var _ filesystem.Driver = (*filesystem.Memory)(nil)

// memoryDisk returns an open disk on the memory driver, holding the file a.txt and the directory dir with the file b.txt
// in it.
func memoryDisk(t *testing.T) *filesystem.FS {
	t.Helper()

	disk := startedOn(t, filesystem.NewMemory())

	require.NoError(t, disk.WriteFile("a.txt", []byte("alpha"), 0o640))
	require.NoError(t, disk.Mkdir("dir", 0o755))
	require.NoError(t, disk.WriteFile("dir/b.txt", []byte("beta"), 0o600))

	return disk
}

// names returns everything on the disk, with what each file holds.
func names(t *testing.T, disk *filesystem.FS) map[string]string {
	t.Helper()

	found := map[string]string{}

	require.NoError(t, disk.Walk("/", func(name string, info os.FileInfo, err error) error {
		if err != nil || name == "/" {
			return err
		}

		if info.IsDir() {
			found[name] = "a directory"

			return nil
		}

		contents, err := disk.ReadFile(name)
		found[name] = string(contents)

		return err
	}))

	return found
}

// untouched is what names gives for a disk memoryDisk returned.
func untouched() map[string]string {
	return map[string]string{"/a.txt": "alpha", "/dir": "a directory", "/dir/b.txt": "beta"}
}

func TestMemoryCreatesNothingWithoutItsParent(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	for what, err := range map[string]error{
		"Create":     second(disk.Create("new/c.txt")),
		"OpenFile":   second(disk.OpenFile("new/c.txt", os.O_WRONLY|os.O_CREATE, 0o600)),
		"WriteFile":  disk.WriteFile("new/c.txt", nil, 0o600),
		"Mkdir":      disk.Mkdir("new/c", 0o755),
		"Rename":     disk.Rename("a.txt", "new/a.txt"),
		"Rename dir": disk.Rename("dir", "new/dir"),
	} {
		require.ErrorIs(t, err, fs.ErrNotExist, what)
	}

	assert.Equal(t, untouched(), names(t, disk))
}

func TestMemoryCreatesNothingUnderOrOverAFile(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	for what, err := range map[string]error{
		"Create":             second(disk.Create("a.txt/c")),
		"WriteFile":          disk.WriteFile("a.txt/c", nil, 0o600),
		"Mkdir under":        disk.Mkdir("a.txt/c", 0o755),
		"MkdirAll under":     disk.MkdirAll("a.txt/c/d", 0o755),
		"MkdirAll over":      disk.MkdirAll("a.txt", 0o755),
		"Rename under":       disk.Rename("dir/b.txt", "a.txt/b.txt"),
		"a directory's file": disk.WriteReader("a.txt/c/d", strings.NewReader("x")),
	} {
		require.ErrorIs(t, err, syscall.ENOTDIR, what)
	}

	require.ErrorIs(t, disk.Mkdir("a.txt", 0o755), fs.ErrExist)
	require.ErrorIs(t, disk.Mkdir("dir", 0o755), fs.ErrExist)
	assert.Equal(t, untouched(), names(t, disk))
}

func TestMemoryMakesEveryMissingParent(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	require.NoError(t, disk.MkdirAll("dir/c/d", 0o750))
	require.NoError(t, disk.MkdirAll("dir/c/d", 0o700), "it's there already")
	require.NoError(t, disk.MkdirAll("/", 0o700), "and so is the root")

	for name, mode := range map[string]os.FileMode{"dir": 0o755, "dir/c": 0o750, "dir/c/d": 0o750} {
		about, err := disk.Stat(name)
		require.NoError(t, err, name)
		assert.Equal(t, fs.ModeDir|mode, about.Mode(), name)
	}
}

func TestMemoryKeepsADirectoryThatHoldsSomething(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	require.ErrorIs(t, disk.Remove("dir"), syscall.ENOTEMPTY)
	assert.Equal(t, untouched(), names(t, disk))

	require.NoError(t, disk.Remove("dir/b.txt"))
	require.NoError(t, disk.Remove("dir"))
	require.ErrorIs(t, disk.Remove("dir"), fs.ErrNotExist)
	require.ErrorIs(t, disk.Remove("a.txt/c"), fs.ErrNotExist)
	assert.Equal(t, map[string]string{"/a.txt": "alpha"}, names(t, disk))
}

func TestMemoryRemovesATree(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)
	require.NoError(t, disk.WriteReader("dir/c/d/e.txt", strings.NewReader("x")))
	require.NoError(t, disk.WriteFile("dir-2", []byte("x"), 0o600))

	for range 2 {
		require.NoError(t, disk.RemoveAll("dir"))
	}

	require.NoError(t, disk.RemoveAll("a.txt/under/it"))
	assert.Equal(t, map[string]string{"/a.txt": "alpha", "/dir-2": "x"}, names(t, disk))
}

func TestMemoryRefusesTheRenamesADiskDoes(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)
	require.NoError(t, disk.Mkdir("empty", 0o755))

	want := untouched()
	want["/empty"] = "a directory"

	for what, tc := range map[string]struct {
		from, to string
		err      error
	}{
		"a file over a directory":                {"a.txt", "dir", fs.ErrExist},
		"a file over an empty one":               {"a.txt", "empty", fs.ErrExist},
		"a directory over a file":                {"dir", "a.txt", syscall.ENOTDIR},
		"a directory over one that holds things": {"empty", "dir", fs.ErrExist},
		"a directory over an empty one":          {"dir", "empty", fs.ErrExist},
		"a directory to its own name":            {"dir", "dir", fs.ErrExist},
		"a directory into itself":                {"dir", "dir/c", syscall.EINVAL},
		"something missing":                      {"c", "d", fs.ErrNotExist},
		"something missing to its own name":      {"c", "c", fs.ErrNotExist},
		"something missing under a file":         {"a.txt/c", "d", fs.ErrNotExist},
	} {
		err := disk.Rename(tc.from, tc.to)

		require.ErrorIs(t, err, tc.err, what)
		require.Equal(t, want, names(t, disk), what)

		problem, ok := errors.AsType[*os.LinkError](err)
		require.True(t, ok, what)
		assert.Equal(t, tc.from, problem.Old, what)
		assert.Equal(t, tc.to, problem.New, what)
	}
}

func TestMemoryRenames(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)
	require.NoError(t, disk.WriteReader("dir/c/d.txt", strings.NewReader("delta")))

	require.NoError(t, disk.Rename("dir", "moved"))
	require.NoError(t, disk.Rename("a.txt", "a.txt"))
	require.NoError(t, disk.Rename("a.txt", "moved/c/a.txt"))
	require.NoError(t, disk.Rename("moved/b.txt", "moved/c/d.txt"), "a file over a file")
	assert.Equal(t, map[string]string{
		"/moved": "a directory", "/moved/c": "a directory", "/moved/c/a.txt": "alpha", "/moved/c/d.txt": "beta",
	}, names(t, disk))
}

func TestMemoryKeepsAnOpenFileThatIsReplacedOrRemoved(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)
	require.NoError(t, disk.WriteFile("a.new", []byte("newer"), 0o600))

	replaced, err := disk.Open("a.txt")
	require.NoError(t, err)

	removed, err := disk.Open("dir/b.txt")
	require.NoError(t, err)

	require.NoError(t, disk.Rename("a.new", "a.txt"))
	require.NoError(t, disk.RemoveAll("dir"))

	for file, want := range map[afero.File]string{replaced: "alpha", removed: "beta"} {
		var copied strings.Builder

		_, err = io.Copy(&copied, file)
		require.NoError(t, err)
		assert.Equal(t, want, copied.String())
	}

	assert.Equal(t, map[string]string{"/a.txt": "newer"}, names(t, disk))
}

func TestMemoryChecksPermissionsAsADiskDoes(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	require.NoError(t, disk.WriteFile("readable", []byte("x"), 0o444))
	require.NoError(t, disk.WriteFile("writable", []byte("x"), 0o222))

	for _, name := range []string{"readable", "a.txt"} {
		file, err := disk.OpenFile(name, os.O_RDONLY, 0)
		require.NoError(t, err, name)

		_, err = io.ReadAll(file)
		require.NoError(t, err, name)
	}

	require.NoError(t, second(disk.OpenFile("writable", os.O_WRONLY, 0)))

	for what, err := range map[string]error{
		"Create":               second(disk.Create("readable")),
		"OpenFile to write":    second(disk.OpenFile("readable", os.O_WRONLY, 0)),
		"OpenFile for both":    second(disk.OpenFile("readable", os.O_RDWR, 0)),
		"Open":                 second(disk.Open("writable")),
		"OpenFile to read":     second(disk.OpenFile("writable", os.O_RDONLY, 0)),
		"OpenFile for both, 2": second(disk.OpenFile("writable", os.O_RDWR, 0)),
	} {
		require.ErrorIs(t, err, fs.ErrPermission, what)
	}
}

func TestMemoryDoesNotTakeADirectoryForAFile(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	for _, flag := range []int{
		os.O_WRONLY, os.O_RDWR, os.O_RDWR | os.O_CREATE, os.O_WRONLY | os.O_APPEND, os.O_CREATE, os.O_TRUNC,
	} {
		require.ErrorIs(t, second(disk.OpenFile("dir", flag, 0o600)), syscall.EISDIR, "%#x", flag)
	}

	require.ErrorIs(t, second(disk.Create("dir")), syscall.EISDIR)
	require.ErrorIs(t, second(disk.OpenFile("dir", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)), fs.ErrExist)
	require.ErrorIs(t, second(disk.ReadFile("dir")), syscall.EISDIR)

	dir, err := disk.Open("dir")
	require.NoError(t, err)

	require.ErrorIs(t, second(dir.Read(make([]byte, 1))), syscall.EISDIR)
	require.ErrorIs(t, second(dir.Read(nil)), syscall.EISDIR)
	require.ErrorIs(t, second(dir.ReadAt(make([]byte, 1), 0)), syscall.EISDIR)
	require.ErrorIs(t, second(dir.Seek(1, io.SeekStart)), syscall.EISDIR)
	require.Error(t, second(dir.Write([]byte("x"))))
	require.Error(t, dir.Truncate(0))

	file, err := disk.Open("a.txt")
	require.NoError(t, err)

	require.ErrorIs(t, second(file.Readdir(-1)), syscall.ENOTDIR)
	require.ErrorIs(t, second(file.Readdirnames(-1)), syscall.ENOTDIR)
}

func TestMemoryLists(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)
	require.NoError(t, disk.WriteFile("dir/a.txt", nil, 0o600))
	require.NoError(t, disk.Mkdir("dir/c", 0o700))

	dir, err := disk.Open("dir")
	require.NoError(t, err)

	// A second time once it's rewound, as os does.
	for range 2 {
		var read []string

		for range 3 {
			some, readErr := dir.Readdirnames(1)
			require.NoError(t, readErr)

			read = append(read, some...)
		}

		assert.Equal(t, []string{"a.txt", "b.txt", "c"}, read)
		require.ErrorIs(t, second(dir.Readdir(1)), io.EOF)

		rest, readErr := dir.Readdir(-1)
		require.NoError(t, readErr)
		assert.Empty(t, rest)

		require.NoError(t, second(dir.Seek(0, io.SeekStart)))
	}

	about, err := disk.Stat("/")
	require.NoError(t, err)
	assert.Equal(t, ".", about.Name(), "the root's name, as os gives it")
}

func TestMemoryTellsOfAFileAsItWas(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	stat, err := disk.Stat("dir/b.txt")
	require.NoError(t, err)

	file, err := disk.Open("dir/b.txt")
	require.NoError(t, err)

	opened, err := file.Stat()
	require.NoError(t, err)

	listed, err := disk.ReadDir("dir")
	require.NoError(t, err)

	lstat, _, err := disk.LstatIfPossible("dir/b.txt")
	require.NoError(t, err)

	kept := []os.FileInfo{stat, opened, listed[0], lstat}
	modified := stat.ModTime()

	require.NoError(t, disk.WriteFile("dir/b.txt", []byte("much longer"), 0o600))
	require.NoError(t, disk.Chmod("dir/b.txt", 0o644))
	require.NoError(t, disk.Chtimes("dir/b.txt", now, now))
	require.NoError(t, disk.Rename("dir/b.txt", "dir/c.txt"))

	for i, about := range kept {
		assert.Equal(t, "b.txt", about.Name(), i)
		assert.EqualValues(t, 4, about.Size(), i)
		assert.Equal(t, os.FileMode(0o600), about.Mode(), i)
		assert.Equal(t, modified, about.ModTime(), i)
		assert.False(t, about.IsDir(), i)
	}

	listed, err = disk.ReadDir("dir")
	require.NoError(t, err)
	assert.EqualValues(t, 11, listed[0].Size())
	assert.Equal(t, "c.txt", listed[0].Name())
	assert.Equal(t, now, listed[0].ModTime())
}

func TestMemoryFilesKeepTheContractsOfIO(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	file, err := disk.Open("a.txt")
	require.NoError(t, err)
	require.NoError(t, iotest.TestReader(file, []byte("alpha")))

	require.NoError(t, second(file.Seek(2, io.SeekStart)))

	for _, tc := range []struct {
		offset int64
		whence int
	}{{-1, io.SeekStart}, {-3, io.SeekCurrent}, {-6, io.SeekEnd}, {0, 3}, {0, -1}} {
		require.ErrorIs(t, second(file.Seek(tc.offset, tc.whence)), syscall.EINVAL, "%v", tc)
	}

	at, err := file.Seek(0, io.SeekCurrent)
	require.NoError(t, err)
	assert.EqualValues(t, 2, at, "a seek that failed leaves the position")

	n, err := file.ReadAt(make([]byte, 1), 99)
	require.ErrorIs(t, err, io.EOF)
	require.NotErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Zero(t, n)
	require.ErrorIs(t, second(file.ReadAt(make([]byte, 1), -1)), syscall.EINVAL)

	require.NoError(t, second(file.Seek(99, io.SeekStart)))
	require.ErrorIs(t, second(file.Read(make([]byte, 1))), io.EOF)
}

func TestMemoryWritesInPlace(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	file, err := disk.OpenFile("a.txt", os.O_RDWR, 0)
	require.NoError(t, err)

	require.NoError(t, second(file.WriteAt([]byte("LP"), 1)))
	require.NoError(t, second(file.WriteString("A")))
	require.NoError(t, second(file.Seek(7, io.SeekStart)))
	require.NoError(t, second(file.Write([]byte("end"))))
	assert.Equal(t, "ALPha\x00\x00end", names(t, disk)["/a.txt"])

	require.NoError(t, file.Truncate(3))
	require.NoError(t, file.Sync())
	assert.Equal(t, "ALP", names(t, disk)["/a.txt"])

	require.ErrorIs(t, second(file.WriteAt([]byte("x"), -1)), syscall.EINVAL)
	require.ErrorIs(t, file.Truncate(-1), syscall.EINVAL)
	assert.Equal(t, "ALP", names(t, disk)["/a.txt"])
}

func TestMemoryFilesDoWhatTheyWereOpenedFor(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	toRead, err := disk.Open("a.txt")
	require.NoError(t, err)

	require.ErrorIs(t, second(toRead.Write([]byte("x"))), syscall.EBADF)
	require.ErrorIs(t, second(toRead.WriteAt([]byte("x"), 0)), syscall.EBADF)
	require.ErrorIs(t, toRead.Truncate(0), syscall.EBADF)

	toWrite, err := disk.OpenFile("a.txt", os.O_WRONLY, 0)
	require.NoError(t, err)

	require.ErrorIs(t, second(toWrite.Read(make([]byte, 1))), syscall.EBADF)
	require.ErrorIs(t, second(toWrite.ReadAt(make([]byte, 1), 0)), syscall.EBADF)
	assert.Equal(t, untouched(), names(t, disk))
}

func TestMemoryAppendsAtTheEnd(t *testing.T) {
	t.Parallel()

	disk := startedOn(t, filesystem.NewMemory())

	one, err := disk.OpenFile("log", os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	require.NoError(t, err)

	two, err := disk.OpenFile("log", os.O_RDWR|os.O_APPEND, 0o600)
	require.NoError(t, err)

	require.NoError(t, second(one.WriteString("one")))
	require.NoError(t, second(two.WriteString("two")))
	require.NoError(t, second(one.Seek(0, io.SeekStart)))
	require.NoError(t, second(one.Write([]byte("three"))))

	got, err := disk.ReadFile("log")
	require.NoError(t, err)
	assert.Equal(t, "onetwothree", string(got))

	at, err := two.Seek(0, io.SeekCurrent)
	require.NoError(t, err)
	assert.EqualValues(t, 6, at, "the position follows what it wrote")

	require.ErrorIs(t, second(two.WriteAt([]byte("x"), 0)), syscall.EINVAL, "an offset is refused, as os does")
}

func TestMemoryEmptiesTheFileThatIsThere(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	reader, err := disk.Open("a.txt")
	require.NoError(t, err)

	file, err := disk.Create("a.txt")
	require.NoError(t, err)
	require.NoError(t, second(file.WriteString("new")))

	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.Equal(t, "new", string(got), "a file that's open is the one that was emptied")

	about, err := disk.Stat("a.txt")
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o640), about.Mode(), "and its mode is kept")
}

func TestMemoryCreatesExclusivelyOnce(t *testing.T) {
	t.Parallel()

	disk := startedOn(t, filesystem.NewMemory())

	var creating sync.WaitGroup

	errs := make(chan error, 10)

	for range 10 {
		creating.Go(func() {
			errs <- second(disk.OpenFile("job.lock", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600))
		})
	}

	creating.Wait()
	close(errs)

	first := 0

	for err := range errs {
		if err == nil {
			first++

			continue
		}

		require.ErrorIs(t, err, fs.ErrExist)
	}

	assert.Equal(t, 1, first)
}

func TestMemoryTimes(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	file, err := disk.OpenFile("a.txt", os.O_WRONLY, 0)
	require.NoError(t, err)

	modified := func() time.Time {
		about, statErr := disk.Stat("a.txt")
		require.NoError(t, statErr)

		return about.ModTime()
	}

	require.NoError(t, disk.Chtimes("a.txt", now, now))
	require.NoError(t, file.Close())
	assert.Equal(t, now, modified(), "closing a file that wasn't written changes nothing")

	require.NoError(t, disk.Chtimes("a.txt", now, time.Time{}))
	assert.Equal(t, now, modified(), "a zero time leaves the one there was, as os has it")

	require.NoError(t, disk.WriteFile("a.txt", []byte("x"), 0))
	assert.NotEqual(t, now, modified())
}

func TestMemoryOwnersAndModes(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	require.NoError(t, disk.Chown("a.txt", 5, 6))
	require.NoError(t, disk.Chown("a.txt", -1, 7))

	about, err := disk.Stat("a.txt")
	require.NoError(t, err)

	owner, ok := about.Sys().(*syscall.Stat_t)
	require.True(t, ok)
	assert.EqualValues(t, 5, owner.Uid, "-1 leaves the one there was, as os has it")
	assert.EqualValues(t, 7, owner.Gid)

	require.NoError(t, disk.Chmod("dir", 0o700))

	about, err = disk.Stat("dir")
	require.NoError(t, err)
	assert.Equal(t, fs.ModeDir|0o700, about.Mode())

	for what, err := range map[string]error{
		"Chmod":   disk.Chmod("missing", 0o600),
		"Chown":   disk.Chown("missing", 1, 1),
		"Chtimes": disk.Chtimes("missing", now, now),
		"Stat":    second(disk.Stat("missing")),
		"Open":    second(disk.Open("missing")),
	} {
		require.ErrorIs(t, err, fs.ErrNotExist, what)
		require.ErrorContains(t, err, " missing: ", "%s names what was asked for", what)
	}
}

func TestMemoryFilesThatAreClosed(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	file, err := disk.OpenFile("a.txt", os.O_RDWR, 0)
	require.NoError(t, err)
	assert.Equal(t, "a.txt", file.Name())
	require.NoError(t, file.Close())

	dir, err := disk.Open("dir")
	require.NoError(t, err)
	require.NoError(t, dir.Close())

	for what, err := range map[string]error{
		"Close":        file.Close(),
		"Read":         second(file.Read(make([]byte, 1))),
		"ReadAt":       second(file.ReadAt(make([]byte, 1), 0)),
		"Write":        second(file.Write([]byte("x"))),
		"WriteAt":      second(file.WriteAt([]byte("x"), 0)),
		"WriteString":  second(file.WriteString("x")),
		"Seek":         second(file.Seek(0, io.SeekStart)),
		"Stat":         second(file.Stat()),
		"Sync":         file.Sync(),
		"Truncate":     file.Truncate(0),
		"Readdir":      second(dir.Readdir(-1)),
		"Readdirnames": second(dir.Readdirnames(-1)),
		"Seek a dir":   second(dir.Seek(0, io.SeekStart)),
	} {
		require.ErrorIs(t, err, fs.ErrClosed, what)
	}
}

func TestMemoryDisksAreApartAndStartEmpty(t *testing.T) {
	t.Parallel()

	one, two := startedOn(t, filesystem.NewMemory()), startedOn(t, filesystem.NewMemory())
	require.NoError(t, one.WriteFile("a.txt", nil, 0o600))

	exists, err := two.Exists("a.txt")
	require.NoError(t, err)
	assert.False(t, exists)

	lc := fxtest.NewLifecycle(t)
	disk := diskOn(t, lc, filesystem.NewMemory())

	lc.RequireStart()
	require.NoError(t, disk.WriteFile("a.txt", nil, 0o600))
	lc.RequireStop()
	lc.RequireStart()
	t.Cleanup(func() { lc.RequireStop() })

	assert.Empty(t, names(t, disk))
}

func TestMemoryPassesForAnIOFS(t *testing.T) {
	t.Parallel()

	require.NoError(t, fstest.TestFS(afero.NewIOFS(memoryDisk(t)), "a.txt", "dir/b.txt"))

	disk, _ := localDisk(t)
	require.NoError(t, disk.WriteReader("dir/b.txt", strings.NewReader("beta")))
	require.NoError(t, fstest.TestFS(afero.NewIOFS(disk), "dir/b.txt"))
}

func TestMemoryTakesCallsFromManyAtOnce(t *testing.T) {
	t.Parallel()

	disk := memoryDisk(t)

	shared, err := disk.OpenFile("log", os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	require.NoError(t, err)

	var working sync.WaitGroup

	for i := range 50 {
		working.Go(func() { assert.NoError(t, churn(disk, shared, i)) })
	}

	working.Wait()

	left, err := disk.ReadDir("dir")
	require.NoError(t, err)
	assert.Len(t, left, 26, "the half that wasn't removed, and the file that was there")

	log, err := disk.Stat("log")
	require.NoError(t, err)
	assert.EqualValues(t, 50, log.Size())
}

// churn writes, renames, lists and removes files of the caller's own on disk, beside what other callers do, and appends to
// the file they share.
func churn(disk *filesystem.FS, shared afero.File, i int) error {
	name, moved := fmt.Sprintf("dir/%d", i), fmt.Sprintf("dir/moved-%d", i)

	errs := []error{
		disk.WriteFile(name, []byte(name), 0o600),
		disk.Rename(name, moved),
		disk.MkdirAll("made/by/all", 0o755),
		second(shared.WriteString("x")),
		second(shared.Seek(0, io.SeekEnd)),
		second(disk.ReadDir("dir")),
		disk.RemoveAll(fmt.Sprintf("made/by/%d", i)),
	}

	if got, err := disk.ReadFile(moved); err != nil || string(got) != name {
		errs = append(errs, fmt.Errorf("%s holds %q: %w", moved, got, err))
	}

	if i%2 == 0 {
		errs = append(errs, disk.Remove(moved))
	}

	return errors.Join(errs...)
}
