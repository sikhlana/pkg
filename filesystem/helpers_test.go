package filesystem_test

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/filesystem"
)

var (
	errRead  = errors.New("the reader gave up")
	errWrite = errors.New("no space left")
	errClose = errors.New("not written out")
)

// wrapped is what a driver of an app's own may make of a standard error.
func wrapped(err error) error {
	return fmt.Errorf("bucket: %w", err)
}

// writers are the two ways of writing a file from a reader.
func writers() map[string]func(disk *filesystem.FS, name string, r io.Reader) error {
	return map[string]func(disk *filesystem.FS, name string, r io.Reader) error{
		"WriteReader":     (*filesystem.FS).WriteReader,
		"SafeWriteReader": (*filesystem.FS).SafeWriteReader,
	}
}

func TestWritingFromAReader(t *testing.T) {
	t.Parallel()

	for method, write := range writers() {
		t.Run(method, func(t *testing.T) {
			t.Parallel()

			disk := openDisk(t, afero.NewMemMapFs())

			require.NoError(t, write(disk, "/2027/01/a.txt", strings.NewReader("alpha")))

			got, err := disk.ReadFile("2027/01/a.txt")
			require.NoError(t, err)
			assert.Equal(t, "alpha", string(got))

			require.NoError(t, write(disk, "b.txt", strings.NewReader("")))

			exists, err := disk.Exists("b.txt")
			require.NoError(t, err)
			assert.True(t, exists)
		})
	}
}

func TestWritingFromAReaderOverAFile(t *testing.T) {
	t.Parallel()

	disk := openDisk(t, afero.NewMemMapFs())
	require.NoError(t, disk.WriteFile("a.txt", []byte("the old contents"), 0o600))

	require.ErrorIs(t, disk.SafeWriteReader("a.txt", strings.NewReader("new")), fs.ErrExist)

	got, err := disk.ReadFile("a.txt")
	require.NoError(t, err)
	assert.Equal(t, "the old contents", string(got))

	require.NoError(t, disk.WriteReader("a.txt", strings.NewReader("new")))

	got, err = disk.ReadFile("a.txt")
	require.NoError(t, err)
	assert.Equal(t, "new", string(got))
}

func TestAFailedWriteFromAReaderIsNeverASuccess(t *testing.T) {
	t.Parallel()

	for method, write := range writers() {
		t.Run(method, func(t *testing.T) {
			t.Parallel()

			ctrl := newController(t)
			files, file := NewMockFs(ctrl), NewMockFile(ctrl)
			disk := openDisk(t, files)

			files.EXPECT().MkdirAll("a", fs.FileMode(0o777)).Return(errDriver)
			require.ErrorIs(t, write(disk, "a/b", strings.NewReader("x")), errDriver, "a parent that can't be made")

			files.EXPECT().OpenFile("taken", gomock.Any(), fs.FileMode(0o666)).Return(nil, syscall.EISDIR)
			require.ErrorIs(
				t,
				write(disk, "taken", strings.NewReader("x")),
				syscall.EISDIR,
				"a file that can't be created",
			)

			files.EXPECT().OpenFile("b", gomock.Any(), gomock.Any()).AnyTimes().Return(file, nil)
			file.EXPECT().WriteString(gomock.Any()).AnyTimes().DoAndReturn(func(s string) (int, error) {
				return file.Write([]byte(s))
			})

			file.EXPECT().Write([]byte("x")).Return(1, nil)
			file.EXPECT().Close()
			require.ErrorIs(
				t,
				write(disk, "b", io.MultiReader(strings.NewReader("x"), iotest.ErrReader(errRead))),
				errRead,
				"a reader that fails halfway",
			)

			file.EXPECT().Write([]byte("x")).Return(0, errWrite)
			file.EXPECT().Close()
			require.ErrorIs(t, write(disk, "b", strings.NewReader("x")), errWrite, "a write that fails")

			file.EXPECT().Write([]byte("xyz")).Return(2, nil)
			file.EXPECT().Close()
			require.ErrorIs(t, write(disk, "b", strings.NewReader("xyz")), io.ErrShortWrite, "a write that stops short")

			file.EXPECT().Write([]byte("x")).Return(1, nil)
			file.EXPECT().Close().Return(errClose)
			require.ErrorIs(t, write(disk, "b", strings.NewReader("x")), errClose, "a close that fails")

			file.EXPECT().Close().Return(errClose)

			err := write(disk, "b", iotest.ErrReader(errRead))
			require.ErrorIs(t, err, errRead, "both")
			require.ErrorIs(t, err, errClose, "both")
		})
	}
}

func TestSafeWriteReaderCreatesExclusively(t *testing.T) {
	t.Parallel()

	files := NewMockFs(newController(t))

	// Nothing looks for the file first, so there's no moment for another caller to create it in.
	files.EXPECT().OpenFile("a", os.O_WRONLY|os.O_CREATE|os.O_EXCL, fs.FileMode(0o666)).Return(nil, fs.ErrExist)

	require.ErrorIs(t, openDisk(t, files).SafeWriteReader("a", strings.NewReader("x")), fs.ErrExist)
}

func TestReadingAndWritingWholeFiles(t *testing.T) {
	t.Parallel()

	disk := openDisk(t, afero.NewMemMapFs())
	require.NoError(t, disk.WriteFile("b.txt", []byte("beta"), 0o640))
	require.NoError(t, disk.WriteFile("a.txt", []byte("alpha"), 0o600))

	got, err := disk.ReadFile("/b.txt")
	require.NoError(t, err)
	assert.Equal(t, "beta", string(got))

	listed, err := disk.ReadDir("/")
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, "a.txt", listed[0].Name())
	assert.Equal(t, "b.txt", listed[1].Name())

	isDir, err := disk.IsDir("a.txt")
	require.NoError(t, err)
	assert.False(t, isDir)

	isDir, err = disk.IsDir("/")
	require.NoError(t, err)
	assert.True(t, isDir)

	_, err = disk.ReadFile("c.txt")
	require.ErrorIs(t, err, fs.ErrNotExist)

	_, err = disk.ReadDir("c")
	require.ErrorIs(t, err, fs.ErrNotExist)

	_, err = disk.IsDir("c")
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestExistence(t *testing.T) {
	t.Parallel()

	files := NewMockFs(newController(t))
	disk := openDisk(t, files)

	// answers gives what Exists and DirExists say of name.
	answers := func(name string) (bool, bool, error) {
		exists, err := disk.Exists(name)
		dirExists, dirErr := disk.DirExists(name)
		require.Equal(t, err, dirErr, name)

		return exists, dirExists, err
	}

	files.EXPECT().Stat("file").AnyTimes().Return(info(t, 0), nil)
	files.EXPECT().Stat("dir").AnyTimes().Return(info(t, fs.ModeDir), nil)

	cases := map[string]struct {
		err     error
		exists  bool
		dir     bool
		wantErr error
	}{
		"file":            {exists: true},
		"dir":             {exists: true, dir: true},
		"missing":         {err: fs.ErrNotExist},
		"wrapped missing": {err: wrapped(fs.ErrNotExist)},
		// A name under a file: each system words it its own way, and one only says that it failed.
		"file/a":   {err: syscall.ENOTDIR},
		"file/a/b": {err: errDriver},
		// A file in a directory that can't be searched.
		"dir/a": {err: fs.ErrPermission, wantErr: fs.ErrPermission},
		"top":   {err: errDriver, wantErr: errDriver},
	}

	for name, tc := range cases {
		if tc.err != nil {
			files.EXPECT().Stat(name).AnyTimes().Return(nil, tc.err)
		}

		exists, dir, err := answers(name)

		require.ErrorIs(t, err, tc.wantErr, name)
		assert.Equal(t, tc.exists, exists, name)
		assert.Equal(t, tc.dir, dir, name)
	}

	// The parent isn't there either, which settles it as well.
	files.EXPECT().Stat("gone/a").AnyTimes().Return(nil, errDriver)
	files.EXPECT().Stat("gone").AnyTimes().Return(nil, fs.ErrNotExist)

	exists, dir, err := answers("gone/a")
	require.NoError(t, err)
	assert.False(t, exists || dir)
}

func TestExistenceOnALostServerAsksOnceMore(t *testing.T) {
	t.Parallel()

	errLost := errors.New("connection lost")

	files := NewMockFs(newController(t))
	disk := openDisk(t, files)

	// Its parents are asked about from the top, and the first has no answer either.
	gomock.InOrder(
		files.EXPECT().Stat("a/b/c/d").Return(nil, errDriver),
		files.EXPECT().Stat("a").Return(nil, errLost),
	)

	_, err := disk.Exists("a/b/c/d")

	require.ErrorIs(t, err, errDriver, "the first error is the one about the name that was asked for")
	require.NotErrorIs(t, err, errLost)
}

func TestExistenceOfANameThatNamesNothing(t *testing.T) {
	t.Parallel()

	disk := openDisk(t, NewMockFs(newController(t))) // Any call to the driver fails the test.

	for _, name := range []string{"", "../a", "a\x00/b"} {
		_, err := disk.Exists(name)
		require.ErrorIs(t, err, fs.ErrInvalid, "%q", name)
	}
}

func TestEmptiness(t *testing.T) {
	t.Parallel()

	disk := openDisk(t, afero.NewMemMapFs())
	require.NoError(t, disk.Mkdir("empty", 0o755))
	require.NoError(t, disk.Mkdir("full", 0o755))
	require.NoError(t, disk.WriteFile("full/blank", nil, 0o600))
	require.NoError(t, disk.WriteFile("full/filled", []byte("x"), 0o600))

	for name, want := range map[string]bool{
		"empty": true, "full": false, "full/blank": true, "full/filled": false, "/": false,
	} {
		got, err := disk.IsEmpty(name)

		require.NoError(t, err, name)
		assert.Equal(t, want, got, name)
	}

	_, err := disk.IsEmpty("missing")
	require.ErrorIs(t, err, fs.ErrNotExist, "afero's gives an error that matches nothing")
}

func TestEmptinessThatCannotBeTold(t *testing.T) {
	t.Parallel()

	ctrl := newController(t)
	files, file := NewMockFs(ctrl), NewMockFile(ctrl)
	disk := openDisk(t, files)

	files.EXPECT().Stat("a").Return(nil, errDriver)

	_, err := disk.IsEmpty("a")
	require.ErrorIs(t, err, errDriver)

	files.EXPECT().Stat("a").AnyTimes().Return(info(t, fs.ModeDir), nil)
	files.EXPECT().Open("a").Return(nil, errDriver)

	_, err = disk.IsEmpty("a")
	require.ErrorIs(t, err, errDriver)

	files.EXPECT().Open("a").AnyTimes().Return(file, nil)
	file.EXPECT().Close().AnyTimes()

	// A loss whose error wraps io.EOF isn't the end of a listing.
	for _, lost := range []error{errDriver, fmt.Errorf("connection lost: %w", io.EOF)} {
		file.EXPECT().Readdirnames(1).Return(nil, lost)

		empty, lostErr := disk.IsEmpty("a")
		require.Equal(t, lost, lostErr)
		assert.False(t, empty, "a directory that couldn't be listed isn't called empty")
	}

	// A driver isn't to give its last entry together with io.EOF, and one that does still has an entry.
	file.EXPECT().Readdirnames(1).Return([]string{"b.txt"}, io.EOF)

	empty, err := disk.IsEmpty("a")
	require.NoError(t, err)
	assert.False(t, empty)
}

// tree returns a disk with files and directories for patterns to match.
func tree(t *testing.T) *filesystem.FS {
	t.Helper()

	disk := openDisk(t, afero.NewMemMapFs())

	for _, name := range []string{
		"inbox/b.csv", "inbox/a.csv", "inbox/a.txt", "inbox/[x].csv", "in-box/c.csv", "top.csv", "2027/01/a.csv", "2027/02/a.csv",
		"2027/notes",
	} {
		require.NoError(t, disk.WriteReader(name, strings.NewReader("x")))
	}

	return disk
}

func TestPatterns(t *testing.T) {
	t.Parallel()

	disk := tree(t)

	for pattern, want := range map[string][]string{
		"inbox/*.csv":         {"inbox/[x].csv", "inbox/a.csv", "inbox/b.csv"},
		"/inbox//*.csv":       {"inbox/[x].csv", "inbox/a.csv", "inbox/b.csv"},
		"*/*.csv":             {"in-box/c.csv", "inbox/[x].csv", "inbox/a.csv", "inbox/b.csv"},
		"*.csv":               {"top.csv"},
		"2027/*/a.csv":        {"2027/01/a.csv", "2027/02/a.csv"},
		"2027/0[2-9]/*":       {"2027/02/a.csv"},
		`inbox/\[x\].csv`:     {"inbox/[x].csv"},
		"inbox/?.csv":         {"inbox/a.csv", "inbox/b.csv"},
		"inbox/a.csv":         {"inbox/a.csv"},
		"inbox":               {"inbox"},
		"/":                   {"."},
		"a/../top*":           {"top.csv"},
		"inbox/*.pdf":         nil,
		"outbox/*.csv":        nil,
		"outbox/a.csv":        nil,
		"top.csv/*":           nil,
		"top.csv/a":           nil,
		"*/01/*":              {"2027/01/a.csv"},
		"2027/*/nothing":      nil,
		"2027/*/*/*":          nil,
		"inbox/*/nothing/*.x": nil,
	} {
		got, err := disk.Glob(pattern)

		require.NoError(t, err, pattern)
		assert.Equal(t, want, got, pattern)
	}
}

func TestPatternsThatMatchNothingEver(t *testing.T) {
	t.Parallel()

	disk := openDisk(t, NewMockFs(newController(t))) // Any call to the driver fails the test.

	for _, pattern := range []string{"[", "a/[b", "nowhere/[a-]/x", "a[/]b", `a\`} {
		_, err := disk.Glob(pattern)
		require.ErrorIs(t, err, path.ErrBadPattern, pattern)
	}

	for _, pattern := range []string{"", "../*.csv", "/../*", "a\x00*", "*/../../*"} {
		_, err := disk.Glob(pattern)
		require.ErrorIs(t, err, fs.ErrInvalid, "%q", pattern)
	}
}

func TestPollingAnInboxThatCannotBeReached(t *testing.T) {
	t.Parallel()

	errLost := errors.New("connection lost")

	ctrl := newController(t)
	files, file := NewMockFs(ctrl), NewMockFile(ctrl)
	disk := openDisk(t, files)

	// The server has gone before anything is asked.
	files.EXPECT().Stat("inbox").Return(nil, errLost)

	got, err := disk.Glob("inbox/*.csv")
	require.ErrorIs(t, err, errLost)
	assert.Empty(t, got)

	// It goes between the questions.
	files.EXPECT().Stat("inbox").AnyTimes().Return(info(t, fs.ModeDir), nil)
	files.EXPECT().Open("inbox").Return(nil, errLost)

	_, err = disk.Glob("inbox/*.csv")
	require.ErrorIs(t, err, errLost)

	files.EXPECT().Open("inbox").Return(file, nil)
	file.EXPECT().Readdirnames(-1).Return([]string{"a.csv"}, errLost)
	file.EXPECT().Close()

	got, err = disk.Glob("inbox/*.csv")
	require.ErrorIs(t, err, errLost)
	assert.Empty(t, got)

	// A name with nothing to match in it is asked about by itself.
	files.EXPECT().Stat("top").Return(nil, errLost)

	_, err = disk.Glob("top")
	require.ErrorIs(t, err, errLost)
}

// guarded is a filesystem with names that can't be asked about or listed.
type guarded struct {
	afero.Fs

	stat, open map[string]error
}

func (g guarded) Stat(name string) (os.FileInfo, error) {
	if err := g.stat[name]; err != nil {
		return nil, err
	}

	return g.Fs.Stat(name)
}

// LstatIfPossible describes what's at name, a link as itself, which can be told of one that can't be followed.
func (g guarded) LstatIfPossible(name string) (os.FileInfo, bool, error) {
	lstater, ok := g.Fs.(afero.Lstater)

	if !ok {
		return nil, false, errors.ErrUnsupported
	}

	return lstater.LstatIfPossible(name)
}

func (g guarded) Open(name string) (afero.File, error) {
	if err := g.open[name]; err != nil {
		return nil, err
	}

	return g.Fs.Open(name)
}

func TestADirectoryInTheMiddleOfAPatternThatCannotBeRead(t *testing.T) {
	t.Parallel()

	files := afero.NewMemMapFs()
	require.NoError(t, files.MkdirAll("a/secret", 0o755))
	require.NoError(t, files.MkdirAll("b/open", 0o755))
	require.NoError(t, afero.WriteFile(files, "b/open/x.csv", nil, 0o600))

	disk := openDisk(t, guarded{Fs: files, open: map[string]error{"a": fs.ErrPermission}})

	_, err := disk.Glob("*/*/x.csv")
	require.ErrorIs(t, err, fs.ErrPermission)

	disk = openDisk(t, guarded{Fs: files, stat: map[string]error{"a": fs.ErrPermission}})

	_, err = disk.Glob("*/*")
	require.ErrorIs(t, err, fs.ErrPermission)

	// One that goes away between being listed and being asked about isn't there, which is no failure.
	gone := wrapped(fs.ErrNotExist)

	for _, disk := range []*filesystem.FS{
		openDisk(t, guarded{Fs: files, stat: map[string]error{"a": gone}}),
		openDisk(t, guarded{Fs: files, open: map[string]error{"a": gone}}),
	} {
		got, globErr := disk.Glob("*/*/x.csv")
		require.NoError(t, globErr)
		assert.Equal(t, []string{"b/open/x.csv"}, got)
	}
}

func TestWalking(t *testing.T) {
	t.Parallel()

	disk := tree(t)
	want := []string{"2027", "2027/01", "2027/01/a.csv", "2027/02", "2027/02/a.csv", "2027/notes"}

	var walked, dirWalked []string

	require.NoError(t, disk.Walk("2027", func(name string, _ os.FileInfo, err error) error {
		walked = append(walked, name)

		return err
	}))
	require.NoError(t, disk.WalkDir("2027", func(name string, _ fs.DirEntry, err error) error {
		dirWalked = append(dirWalked, name)

		return err
	}))

	assert.Equal(t, want, walked)
	assert.Equal(t, want, dirWalked)
}

func TestAWalkVisitsADirectoryItCannotReadTwice(t *testing.T) {
	t.Parallel()

	files := afero.NewMemMapFs()
	require.NoError(t, files.MkdirAll("a/secret", 0o755))

	disk := openDisk(t, guarded{Fs: files, open: map[string]error{"a/secret": fs.ErrPermission}})

	var walked, dirWalked []error

	require.NoError(t, disk.Walk("a", func(name string, _ os.FileInfo, err error) error {
		if name == "a/secret" {
			walked = append(walked, err)
		}

		return nil
	}))
	require.NoError(t, disk.WalkDir("a", func(name string, _ fs.DirEntry, err error) error {
		if name == "a/secret" {
			dirWalked = append(dirWalked, err)
		}

		return nil
	}))

	assert.Equal(t, []error{nil, fs.ErrPermission}, walked)
	assert.Equal(t, walked, dirWalked)
}

func TestAWalkThatItsFunctionEndsIsNoFailure(t *testing.T) {
	t.Parallel()

	disk := tree(t)

	for _, stop := range []error{filepath.SkipAll, filepath.SkipDir} {
		for _, at := range []string{"2027", "2027/notes"} {
			require.NoError(t, disk.Walk("2027", func(name string, _ os.FileInfo, _ error) error {
				if name == at {
					return stop
				}

				return nil
			}), "%v at %s", stop, at)
			require.NoError(t, disk.WalkDir("2027", func(name string, _ fs.DirEntry, _ error) error {
				if name == at {
					return stop
				}

				return nil
			}), "%v at %s", stop, at)
		}
	}

	require.ErrorIs(t, disk.Walk("/", func(string, os.FileInfo, error) error { return errRead }), errRead)
}

func TestTemporaryFilesStayOnTheDisk(t *testing.T) {
	t.Parallel()

	disk := openDisk(t, afero.NewMemMapFs())
	require.NoError(t, disk.Mkdir("work", 0o755))

	for dir, parent := range map[string]string{"": ".", "/": ".", ".": ".", "work": "work", "/work/": "work"} {
		file, err := disk.TempFile(dir, "upload-*.csv")
		require.NoError(t, err, dir)
		assert.Equal(t, parent, path.Dir(file.Name()), dir)
		assert.Regexp(t, `^upload-.+\.csv$`, path.Base(file.Name()), dir)

		_, err = file.WriteString("x")
		require.NoError(t, err, dir)
		require.NoError(t, file.Close(), dir)
		require.NoError(t, disk.Remove(file.Name()), "the name is one the disk takes")

		name, err := disk.TempDir(dir, "batch-")
		require.NoError(t, err, dir)
		assert.Equal(t, parent, path.Dir(name), dir)
		assert.Regexp(t, `^batch-.+$`, path.Base(name), dir)

		isDir, err := disk.IsDir(name)
		require.NoError(t, err, dir)
		assert.True(t, isDir, dir)
	}
}

func TestTemporaryNamesThatAreTaken(t *testing.T) {
	t.Parallel()

	ctrl := newController(t)
	files, file := NewMockFs(ctrl), NewMockFile(ctrl)
	disk := openDisk(t, files)

	var tried []string

	files.EXPECT().OpenFile(gomock.Any(), os.O_RDWR|os.O_CREATE|os.O_EXCL, fs.FileMode(0o600)).Times(3).
		DoAndReturn(func(name string, _ int, _ os.FileMode) (afero.File, error) {
			if tried = append(tried, name); len(tried) < 3 {
				return nil, wrapped(fs.ErrExist)
			}

			return file, nil
		})

	got, err := disk.TempFile("", "a")
	require.NoError(t, err)
	assert.Same(t, file, got)
	assert.NotEqual(t, tried[0], tried[1])

	files.EXPECT().Mkdir(gomock.Any(), fs.FileMode(0o700)).Return(wrapped(fs.ErrExist))
	files.EXPECT().Mkdir(gomock.Any(), fs.FileMode(0o700)).Return(nil)

	_, err = disk.TempDir("", "a")
	require.NoError(t, err)

	// A driver that always says so doesn't keep the caller for ever.
	files.EXPECT().Mkdir(gomock.Any(), fs.FileMode(0o700)).MinTimes(2).Return(fs.ErrExist)

	name, err := disk.TempDir("", "a")
	require.ErrorIs(t, err, fs.ErrExist)
	assert.Empty(t, name)
}

func TestTemporaryFilesThatCannotBeMade(t *testing.T) {
	t.Parallel()

	files := NewMockFs(newController(t))
	disk := openDisk(t, files)

	files.EXPECT().OpenFile(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, fs.ErrNotExist)

	file, err := disk.TempFile("missing", "a")
	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.Nil(t, file)

	files.EXPECT().Mkdir(gomock.Any(), gomock.Any()).Return(errDriver)

	_, err = disk.TempDir("", "a")
	require.ErrorIs(t, err, errDriver)

	// None of these reaches the driver.
	for dir, pattern := range map[string]string{"..": "a", "/..": "a", "a\x00": "a", "ok": "../a", "": "a/b"} {
		_, err = disk.TempFile(dir, pattern)
		require.ErrorIs(t, err, fs.ErrInvalid, "%q %q", dir, pattern)

		_, err = disk.TempDir(dir, pattern)
		require.ErrorIs(t, err, fs.ErrInvalid, "%q %q", dir, pattern)
	}
}

func TestEveryHelperOutsideTheAppsRunFails(t *testing.T) {
	t.Parallel()

	lc := fxtest.NewLifecycle(t)
	disk := diskOver(t, lc, NewMockFs(newController(t))) // Any call to the driver's files fails the test.

	helpers := map[string]func() error{
		"ReadFile":        func() error { return second(disk.ReadFile("a/b")) },
		"WriteFile":       func() error { return disk.WriteFile("a/b", nil, 0o600) },
		"WriteReader":     func() error { return disk.WriteReader("a/b", strings.NewReader("x")) },
		"SafeWriteReader": func() error { return disk.SafeWriteReader("a/b", strings.NewReader("x")) },
		"ReadDir":         func() error { return second(disk.ReadDir("a/b")) },
		"Exists":          func() error { return second(disk.Exists("a/b")) },
		"DirExists":       func() error { return second(disk.DirExists("a/b")) },
		"IsDir":           func() error { return second(disk.IsDir("a/b")) },
		"IsEmpty":         func() error { return second(disk.IsEmpty("a/b")) },
		"Glob":            func() error { return second(disk.Glob("a/*/b")) },
		"Glob of a name":  func() error { return second(disk.Glob("a/b")) },
		"TempFile":        func() error { return second(disk.TempFile("", "a")) },
		"TempDir":         func() error { return second(disk.TempDir("", "a")) },
		"Walk": func() error {
			return disk.Walk("a/b", func(_ string, _ os.FileInfo, err error) error { return err })
		},
		"WalkDir": func() error {
			return disk.WalkDir("a/b", func(_ string, _ fs.DirEntry, err error) error { return err })
		},
	}

	for _, when := range []string{"before the start", "after the stop"} {
		for name, call := range helpers {
			require.ErrorIs(t, call(), filesystem.ErrNotStarted, "%s %s", name, when)
		}

		if when == "before the start" {
			lc.RequireStart().RequireStop()
		}
	}
}
