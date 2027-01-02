package filesystem_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/filesystem"
)

var (
	_ afero.Fs      = (*filesystem.FS)(nil)
	_ afero.Lstater = (*filesystem.FS)(nil)
)

// now is the time the tests give a file.
var now = time.Unix(1_800_000_000, 0)

// calls are the methods that take one name, each as a call on a disk that returns its error.
func calls() map[string]func(disk *filesystem.FS, name string) error {
	return map[string]func(disk *filesystem.FS, name string) error{
		"Create": func(disk *filesystem.FS, name string) error {
			_, err := disk.Create(name)

			return err
		},
		"Open": func(disk *filesystem.FS, name string) error {
			_, err := disk.Open(name)

			return err
		},
		"OpenFile": func(disk *filesystem.FS, name string) error {
			_, err := disk.OpenFile(name, os.O_RDWR, 0o600)

			return err
		},
		"Stat": func(disk *filesystem.FS, name string) error {
			_, err := disk.Stat(name)

			return err
		},
		"LstatIfPossible": func(disk *filesystem.FS, name string) error {
			_, _, err := disk.LstatIfPossible(name)

			return err
		},
		"Mkdir":       func(disk *filesystem.FS, name string) error { return disk.Mkdir(name, 0o700) },
		"MkdirAll":    func(disk *filesystem.FS, name string) error { return disk.MkdirAll(name, 0o700) },
		"Remove":      (*filesystem.FS).Remove,
		"RemoveAll":   (*filesystem.FS).RemoveAll,
		"Rename from": func(disk *filesystem.FS, name string) error { return disk.Rename(name, "elsewhere") },
		"Rename to":   func(disk *filesystem.FS, name string) error { return disk.Rename("elsewhere", name) },
		"Chmod":       func(disk *filesystem.FS, name string) error { return disk.Chmod(name, 0o600) },
		"Chown":       func(disk *filesystem.FS, name string) error { return disk.Chown(name, 1, 2) },
		"Chtimes":     func(disk *filesystem.FS, name string) error { return disk.Chtimes(name, now, now) },
	}
}

// expectCalls makes files expect each of calls once, all with name.
func expectCalls(files *MockFs, name string) {
	files.EXPECT().Create(name).Return(nil, errDriver)
	files.EXPECT().Open(name).Return(nil, errDriver)
	files.EXPECT().OpenFile(name, os.O_RDWR, fs.FileMode(0o600)).Return(nil, errDriver)
	files.EXPECT().Stat(name).Times(2).Return(nil, errDriver) // LstatIfPossible asks it too, the mock having no Lstat.
	files.EXPECT().Mkdir(name, fs.FileMode(0o700)).Return(errDriver)
	files.EXPECT().MkdirAll(name, fs.FileMode(0o700)).Return(errDriver)
	files.EXPECT().Remove(name).Return(errDriver)
	files.EXPECT().RemoveAll(name).Return(errDriver)
	files.EXPECT().Rename(name, "elsewhere").Return(errDriver)
	files.EXPECT().Rename("elsewhere", name).Return(errDriver)
	files.EXPECT().Chmod(name, fs.FileMode(0o600)).Return(errDriver)
	files.EXPECT().Chown(name, 1, 2).Return(errDriver)
	files.EXPECT().Chtimes(name, now, now).Return(errDriver)
}

func TestEveryCallGetsItsNameCleanedAndItsErrorBack(t *testing.T) {
	t.Parallel()

	for name, cleaned := range map[string]string{
		"may.csv":      "may.csv",
		"/may.csv":     "may.csv",
		"//may.csv":    "may.csv",
		".//may.csv/":  "may.csv",
		"a/../may.csv": "may.csv",
		"..data":       "..data",
		"...":          "...",
		"caf\xe9.txt":  "caf\xe9.txt",
		"a\\b\n\x7f":   "a\\b\n\x7f",
		"a name":       "a name",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			files := NewMockFs(newController(t))
			expectCalls(files, cleaned)

			disk := openDisk(t, files)

			for method, call := range calls() {
				require.ErrorIs(t, call(disk, name), errDriver, method)
			}
		})
	}
}

func TestNamesBelowTheRoot(t *testing.T) {
	t.Parallel()

	files := NewMockFs(newController(t))
	disk := openDisk(t, files)

	for name, cleaned := range map[string]string{
		"reports/may.csv":         "reports/may.csv",
		"/reports/may.csv":        "reports/may.csv",
		"./reports//may.csv":      "reports/may.csv",
		"reports/./may.csv":       "reports/may.csv",
		"..data/key":              "..data/key",
		"a/../reports/may.csv":    "reports/may.csv",
		"reports/2027/../may.csv": "reports/may.csv",
		".":                       ".",
		"/":                       ".",
		"//":                      ".",
		"./":                      ".",
		"a/..":                    ".",
	} {
		files.EXPECT().Open(cleaned).Return(nil, errDriver)

		_, err := disk.Open(name)
		require.ErrorIs(t, err, errDriver, name)
	}
}

func TestNamesThatNameNothingNeverReachTheDriver(t *testing.T) {
	t.Parallel()

	disk := openDisk(t, NewMockFs(newController(t))) // Any call to the driver fails the test.

	for _, name := range []string{
		"", "a\x00b", "\x00", "..", "../", "/..", "//../a", "../../etc/passwd", "a/../../b", "./..", "a/b/../../../c",
	} {
		for method, call := range calls() {
			err := call(disk, name)

			require.ErrorIs(t, err, fs.ErrInvalid, "%s %q", method, name)

			problem, ok := errors.AsType[*fs.PathError](err)
			require.True(t, ok, "%s %q", method, name)
			assert.Equal(t, name, problem.Path, "%s %q", method, name)
		}
	}
}

func TestTheRootStays(t *testing.T) {
	t.Parallel()

	disk := openDisk(t, NewMockFs(newController(t))) // Any call to the driver fails the test.

	for _, root := range []string{"/", ".", "./", "//", "a/.."} {
		require.ErrorIs(t, disk.Remove(root), fs.ErrInvalid, root)
		require.ErrorIs(t, disk.RemoveAll(root), fs.ErrInvalid, root)
		require.ErrorIs(t, disk.Rename(root, "elsewhere"), fs.ErrInvalid, root)
		require.ErrorIs(t, disk.Rename("elsewhere", root), fs.ErrInvalid, root)
	}
}

func TestOnlyPermissionsOfANewFilesModeReachTheDriver(t *testing.T) {
	t.Parallel()

	files := NewMockFs(newController(t))
	disk := openDisk(t, files)

	const mode = fs.ModeDir | fs.ModeSticky | fs.ModeSetuid | 0o751

	files.EXPECT().Mkdir("a", fs.FileMode(0o751))
	files.EXPECT().MkdirAll("a/b", fs.FileMode(0o751))
	files.EXPECT().OpenFile("c", os.O_CREATE, fs.FileMode(0o751))

	require.NoError(t, disk.Mkdir("a", mode))
	require.NoError(t, disk.MkdirAll("a/b", mode))

	_, err := disk.OpenFile("c", os.O_CREATE, mode)
	require.NoError(t, err)

	files.EXPECT().Chmod("c", mode)
	require.NoError(t, disk.Chmod("c", mode), "a change of mode arrives whole, for the driver to do or refuse")
}

func TestAFileComesBackAsTheDriversOwn(t *testing.T) {
	t.Parallel()

	ctrl := newController(t)
	files, file := NewMockFs(ctrl), NewMockFile(ctrl)
	disk := openDisk(t, files)

	files.EXPECT().Create("a").Return(file, nil)
	files.EXPECT().Open("a").Return(file, nil)
	files.EXPECT().OpenFile("a", os.O_RDWR, fs.FileMode(0)).Return(file, nil)

	for _, open := range []func() (afero.File, error){
		func() (afero.File, error) { return disk.Create("a") },
		func() (afero.File, error) { return disk.Open("a") },
		func() (afero.File, error) { return disk.OpenFile("a", os.O_RDWR, 0) },
	} {
		got, err := open()

		require.NoError(t, err)
		assert.Same(t, file, got)
	}
}

func TestEveryCallOutsideTheAppsRunFails(t *testing.T) {
	t.Parallel()

	lc := fxtest.NewLifecycle(t)
	disk := diskOver(t, lc, NewMockFs(newController(t))) // Any call to the driver's files fails the test.

	requireNotStarted := func(when string) {
		for method, call := range calls() {
			err := call(disk, "a/b")

			require.ErrorIs(t, err, filesystem.ErrNotStarted, "%s %s", method, when)

			_, ok := errors.AsType[*fs.PathError](err)
			assert.True(t, ok, "%s %s", method, when)
		}
	}

	requireNotStarted("before the start")
	lc.RequireStart().RequireStop()
	requireNotStarted("after the stop")
}

func TestADisksNameIsItsOwn(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "uploads", openDisk(t, afero.NewMemMapFs()).Name())
}

// linked is a driver's filesystem that can ask about a link itself.
type linked struct {
	afero.Fs

	asked string
}

func (l *linked) LstatIfPossible(name string) (os.FileInfo, bool, error) {
	l.asked = name

	return nil, true, errDriver
}

func TestLstatIsTheDriversWhenItHasOne(t *testing.T) {
	t.Parallel()

	files := &linked{}

	_, asked, err := openDisk(t, files).LstatIfPossible("/a/b")

	require.ErrorIs(t, err, errDriver)
	assert.True(t, asked)
	assert.Equal(t, "a/b", files.asked)

	plain := afero.NewMemMapFs()
	require.NoError(t, afero.WriteFile(plain, "a", []byte("abc"), 0o600))

	info, asked, err := openDisk(t, plain).LstatIfPossible("a")

	require.NoError(t, err)
	assert.False(t, asked)
	assert.EqualValues(t, 3, info.Size())
}

func TestRemovingEverythingUnderAFileSucceeds(t *testing.T) {
	t.Parallel()

	files := NewMockFs(newController(t))
	disk := openDisk(t, files)

	// A local disk answers that the parent isn't a directory: nothing can be there, so there's nothing left to remove.
	files.EXPECT().RemoveAll("a/b.txt/c").Return(syscall.ENOTDIR)
	files.EXPECT().Stat("a").Return(info(t, fs.ModeDir), nil)
	files.EXPECT().Stat("a/b.txt").Return(info(t, 0), nil)

	require.NoError(t, disk.RemoveAll("a/b.txt/c"))

	// A removal that was refused is still an error, and so is one that ran into something going away meanwhile.
	for _, refused := range []error{errDriver, fs.ErrNotExist} {
		files.EXPECT().RemoveAll("a/d").Return(refused)
		files.EXPECT().Stat("a").Return(info(t, fs.ModeDir), nil)

		require.ErrorIs(t, disk.RemoveAll("a/d"), refused)
	}
}

func FuzzNameThatReachesTheDriver(f *testing.F) {
	for _, name := range []string{"a", "/a/b", "../a", "a/../..", ".", "", "a\x00", "caf\xe9", "..a/./b//", "//..//"} {
		f.Add(name)
	}

	files := &recorder{}
	lc := fxtest.NewLifecycle(f)

	disks, err := filesystem.New(filesystem.Params{
		Lifecycle: lc,
		Drivers:   map[string]filesystem.Driver{"uploads": files},
	})
	require.NoError(f, err)

	disk, err := disks.Disk("uploads")
	require.NoError(f, err)
	lc.RequireStart()
	f.Cleanup(func() { lc.RequireStop() })

	f.Fuzz(func(t *testing.T, name string) {
		files.names = nil

		if _, refused := disk.Stat(name); refused != nil {
			require.ErrorIs(t, refused, fs.ErrInvalid)
			require.Empty(t, files.names, "a refused name doesn't reach the driver")

			return
		}

		require.Len(t, files.names, 1)
		require.True(t, fs.ValidPath(strings.ToValidUTF8(files.names[0], "?")), "%q", files.names[0])
		require.NotContains(t, files.names[0], "\x00")
	})
}

// recorder is a driver, and its filesystem, that keeps the names it's asked about.
type recorder struct {
	afero.Fs

	names []string
}

func (r *recorder) Open(context.Context) (afero.Fs, error) { return recorded{r}, nil }

func (*recorder) Close(context.Context) error { return nil }

// recorded is the filesystem of a recorder.
type recorded struct{ *recorder }

func (r recorded) Open(string) (afero.File, error) { return nil, errDriver }

func (r recorded) Stat(name string) (os.FileInfo, error) {
	r.names = append(r.names, name)

	return nil, nil //nolint:nilnil // Nothing looks at what's there.
}
