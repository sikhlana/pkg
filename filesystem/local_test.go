package filesystem_test

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/filesystem"
)

var _ filesystem.Driver = (*filesystem.Local)(nil)

// localDisk returns an open disk on the local driver, and its root.
func localDisk(t *testing.T) (*filesystem.FS, string) {
	t.Helper()

	dir := t.TempDir()

	return startedOn(t, filesystem.NewLocal(filesystem.LocalConfig{Root: dir})), dir
}

func TestALinkThatLeadsOut(t *testing.T) {
	t.Parallel()

	disk, dir := localDisk(t)
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret")

	require.NoError(t, os.WriteFile(secret, []byte("kept"), 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "out")))
	require.NoError(t, os.Symlink(secret, filepath.Join(dir, "file")))

	up, err := filepath.Rel(dir, outside)
	require.NoError(t, err)
	require.NoError(t, os.Symlink(up, filepath.Join(dir, "up")))

	for _, name := range []string{"out/secret", "file", "up/secret"} {
		_, err = disk.ReadFile(name)
		require.Error(t, err, name)

		require.Error(t, disk.WriteFile(name, []byte("changed"), 0o600), name)
	}

	for _, name := range []string{"out/new", "up/new"} {
		require.Error(t, disk.WriteFile(name, nil, 0o600), name)
		require.Error(t, disk.Mkdir(name, 0o700), name)
	}

	for _, link := range []string{"out", "file", "up"} {
		require.NoError(t, disk.RemoveAll(link), "the link goes, and not what it leads to")
	}

	got, err := os.ReadFile(secret)
	require.NoError(t, err)
	assert.Equal(t, "kept", string(got))

	left, err := os.ReadDir(outside)
	require.NoError(t, err)
	assert.Len(t, left, 1)
}

func TestALinkThatStaysInside(t *testing.T) {
	t.Parallel()

	disk, dir := localDisk(t)

	require.NoError(t, disk.Mkdir("2027", 0o755))
	require.NoError(t, disk.WriteFile("2027/a.txt", []byte("this year's"), 0o600))
	require.NoError(t, os.Symlink("2027", filepath.Join(dir, "current")))

	got, err := disk.ReadFile("current/a.txt")
	require.NoError(t, err)
	assert.Equal(t, "this year's", string(got))

	// An absolute one is refused wherever it leads, which is os.Root's rule.
	require.NoError(t, os.Symlink(filepath.Join(dir, "2027"), filepath.Join(dir, "absolute")))

	_, err = disk.ReadFile("absolute/a.txt")
	require.Error(t, err)
}

func TestAPatternFailsAtALinkTheDiskCannotFollow(t *testing.T) {
	t.Parallel()

	for name, target := range map[string]func(dir string) string{
		"one that leads out": func(string) string { return "/etc" },
		"one that loops":     func(string) string { return "link" },
		"an absolute one":    func(dir string) string { return filepath.Join(dir, "real") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			disk, dir := localDisk(t)
			require.NoError(t, disk.Mkdir("real", 0o755))
			require.NoError(t, disk.WriteFile("real/a.csv", nil, 0o600))
			require.NoError(t, os.Symlink(target(dir), filepath.Join(dir, "link")))

			// An inbox that's such a link isn't taken for an empty one, whether a wildcard matched it or the pattern names it.
			for _, pattern := range []string{"*/*.csv", "*/a.csv", "link/*.csv", "link/a.csv"} {
				got, err := disk.Glob(pattern)

				require.ErrorContains(t, err, " link", "%s: the error names the link", pattern)
				assert.Empty(t, got, pattern)
			}

			for pattern, want := range map[string][]string{
				"real/*.csv": {"real/a.csv"},
				"*":          {"link", "real"}, // The link itself is there.
				"link":       {"link"},
			} {
				got, err := disk.Glob(pattern)

				require.NoError(t, err, pattern)
				assert.Equal(t, want, got, pattern)
			}
		})
	}
}

func TestAPatternLeavesOutALinkWithNoTarget(t *testing.T) {
	t.Parallel()

	disk, dir := localDisk(t)
	require.NoError(t, disk.Mkdir("real", 0o755))
	require.NoError(t, disk.WriteFile("real/a.csv", nil, 0o600))
	require.NoError(t, os.Symlink("missing", filepath.Join(dir, "link")))

	for pattern, want := range map[string][]string{
		"*/*.csv": {"real/a.csv"}, "*/a.csv": {"real/a.csv"}, "link/*.csv": nil, "link/a.csv": nil,
	} {
		got, err := disk.Glob(pattern)

		require.NoError(t, err, pattern)
		assert.Equal(t, want, got, pattern)
	}
}

func TestAPatternFailsThroughALinkToAStaleMount(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "mnt", "data"), 0o700))
	require.NoError(t, os.Symlink("mnt/data", filepath.Join(dir, "current")))

	driver := filesystem.NewLocal(filesystem.LocalConfig{Root: dir})

	files, err := driver.Open(t.Context())
	require.NoError(t, err)

	t.Cleanup(func() { require.NoError(t, driver.Close(t.Context())) })

	stale := &fs.PathError{Op: "stat", Path: "current", Err: syscall.EIO}
	disk := openDisk(t, guarded{Fs: files, stat: map[string]error{"current": stale}})

	// The driver can still tell that it's a link, which is no reason to pass it by.
	for _, pattern := range []string{"current/*.csv", "*/*.csv"} {
		_, err = disk.Glob(pattern)
		require.ErrorIs(t, err, stale, pattern)
	}
}

func TestAPatternBesideADirectoryOnlyRootMayRead(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root reads every directory")
	}

	// As the top of an ext4 volume has it.
	disk, _ := localDisk(t)
	require.NoError(t, disk.Mkdir("lost+found", 0))
	require.NoError(t, disk.Mkdir("inbox", 0o755))
	require.NoError(t, disk.WriteFile("inbox/a.csv", nil, 0o600))

	_, err := disk.Glob("*/*.csv")
	require.ErrorIs(t, err, fs.ErrPermission)
	require.ErrorContains(t, err, "lost+found")

	got, err := disk.Glob("inbox/*.csv")
	require.NoError(t, err)
	assert.Equal(t, []string{"inbox/a.csv"}, got)
}

func TestAPatternFailsForADirectoryThatCannotBeRead(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root reads every directory")
	}

	disk, dir := localDisk(t)
	require.NoError(t, disk.MkdirAll("real/secret", 0o755))
	require.NoError(t, disk.WriteFile("real/a.csv", nil, 0o600))
	require.NoError(t, os.Symlink("real/secret", filepath.Join(dir, "link")))
	require.NoError(t, disk.Chmod("real", 0))

	// The directory's own permissions are given back for it to be removed.
	t.Cleanup(func() { require.NoError(t, os.Chmod(filepath.Join(dir, "real"), 0o700)) })

	// The link leads to a directory that's there, and that can't be reached through it either.
	for _, pattern := range []string{"*/*.csv", "*/a.csv", "real/*", "real/secret/*", "link/*.csv", "link/a.csv"} {
		_, err := disk.Glob(pattern)
		require.ErrorIs(t, err, fs.ErrPermission, pattern)
	}
}

// publish replaces a file others read, as the README has it.
func publish(uploads *filesystem.FS, feed []byte) error {
	next := "feed.json." + rand.Text()

	err := uploads.WriteFile(next, feed, 0o644)
	if err == nil {
		err = uploads.Rename(next, "feed.json")
	}

	if err != nil {
		return errors.Join(err, uploads.RemoveAll(next))
	}

	return nil
}

func TestReplacingAFileOthersRead(t *testing.T) {
	t.Parallel()

	disk, dir := localDisk(t)
	require.NoError(t, disk.WriteFile("feed.json", []byte("old"), 0o644))

	before, err := disk.Stat("feed.json")
	require.NoError(t, err)
	require.NoError(t, publish(disk, []byte("new")))

	after, err := disk.Stat("feed.json")
	require.NoError(t, err)
	assert.Equal(t, before.Mode(), after.Mode(), "whoever could read it still can")

	got, err := disk.ReadFile("feed.json")
	require.NoError(t, err)
	assert.Equal(t, "new", string(got))

	// What was written is removed when it can't take the file's place.
	require.NoError(t, disk.Remove("feed.json"))
	require.NoError(t, disk.Mkdir("feed.json", 0o755))
	require.ErrorIs(t, publish(disk, []byte("newer")), fs.ErrExist)

	left, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, left, 1, "only what was there")

	// Nor does a write that failed before there was a file hide why.
	if os.Geteuid() != 0 {
		require.NoError(t, os.Chmod(dir, 0o500))
		require.ErrorIs(t, publish(disk, []byte("newest")), fs.ErrPermission)
		require.NoError(t, os.Chmod(dir, 0o700))
	}
}

func TestALocalRootThatIsNotThere(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "volume")
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))

	for _, root := range []string{missing, file, ""} {
		lc := fxtest.NewLifecycle(t)
		diskOn(t, lc, filesystem.NewLocal(filesystem.LocalConfig{Root: root}))

		err := lc.Start(t.Context())

		require.Error(t, err, root)
		require.ErrorContains(t, err, "opening disk uploads", root)
		require.ErrorContains(t, err, root)
	}

	_, err := os.Stat(missing)
	require.ErrorIs(t, err, fs.ErrNotExist, "it isn't created")
}

func TestARelativeLocalRoot(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "var", "files"), 0o700))
	t.Chdir(dir)

	disk := startedOn(t, filesystem.NewLocal(filesystem.LocalConfig{Root: "var/files"}))

	t.Chdir(t.TempDir())
	require.NoError(t, disk.WriteFile("a.txt", []byte("x"), 0o600), "moving the process afterwards changes nothing")

	got, err := os.ReadFile(filepath.Join(dir, "var", "files", "a.txt"))
	require.NoError(t, err)
	assert.Equal(t, "x", string(got))
}

func TestCopyingATreeWithItsModes(t *testing.T) {
	t.Parallel()

	from, _ := localDisk(t)
	to, _ := localDisk(t)

	require.NoError(t, from.Mkdir("a", 0o755))
	require.NoError(t, from.Chmod("a", 0o755))
	require.NoError(t, from.WriteFile("a/b", nil, 0o640))

	dir, err := from.Stat("a")
	require.NoError(t, err)
	require.NotEqual(t, dir.Mode().Perm(), dir.Mode(), "its mode also says that it's a directory")

	require.NoError(t, to.Mkdir("a", dir.Mode()))
	require.NoError(t, to.MkdirAll("b/c", dir.Mode()))

	made, err := to.Stat("a")
	require.NoError(t, err)
	assert.Zero(t, made.Mode().Perm()&^0o755, "its permissions, less what the umask takes")
	assert.Equal(t, os.FileMode(0o700), made.Mode().Perm()&0o700)
	assert.True(t, made.IsDir())

	file, err := from.Stat("a/b")
	require.NoError(t, err)

	copied, err := to.OpenFile("a/b", os.O_WRONLY|os.O_CREATE, file.Mode()|fs.ModeSticky)
	require.NoError(t, err)
	require.NoError(t, copied.Close())
}

func TestALocalFileKeepsTheQuickWaysOfCopying(t *testing.T) {
	t.Parallel()

	disk, _ := localDisk(t)

	require.NoError(t, disk.Mkdir("a", 0o755))

	for name, open := range map[string]func() (afero.File, error){
		"Create":   func() (afero.File, error) { return disk.Create("/a/b.txt") },
		"Open":     func() (afero.File, error) { return disk.Open("a//b.txt") },
		"OpenFile": func() (afero.File, error) { return disk.OpenFile("a/b.txt", os.O_RDWR, 0) },
	} {
		if name != "Create" {
			require.NoError(t, disk.WriteFile("a/b.txt", []byte("x"), 0o600))
		}

		file, err := open()
		require.NoError(t, err, name)

		assert.Implements(t, (*io.WriterTo)(nil), file, name)
		assert.Implements(t, (*io.ReaderFrom)(nil), file, name)
		assert.Implements(t, (*syscall.Conn)(nil), file, name)
		assert.Implements(t, (*fs.ReadDirFile)(nil), file, name)
		assert.Equal(t, "a/b.txt", file.Name(), "its name is the disk's, and not a path of the system's")

		require.NoError(t, file.Close(), name)
	}
}

func TestALocalFilesNameCanBeGivenBack(t *testing.T) {
	t.Parallel()

	disk, dir := localDisk(t)

	require.NoError(t, disk.Mkdir("a", 0o755))

	file, err := disk.Create("a/b.txt")
	require.NoError(t, err)
	require.NoError(t, file.Close())
	require.NoError(t, disk.Remove(file.Name()))

	_, err = os.Stat(filepath.Join(dir, "a", "b.txt"))
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestALocalLinkCanBeMadeAndTold(t *testing.T) {
	t.Parallel()

	driver := filesystem.NewLocal(filesystem.LocalConfig{Root: t.TempDir()})

	files, err := driver.Open(t.Context())
	require.NoError(t, err)

	t.Cleanup(func() { require.NoError(t, driver.Close(t.Context())) })

	linker, ok := files.(afero.Linker)
	require.True(t, ok, "the conformance suite makes links through it")

	require.NoError(t, files.Mkdir("a", 0o755))
	require.NoError(t, linker.SymlinkIfPossible("a", "b"))

	lstater, ok := files.(afero.Lstater)
	require.True(t, ok)

	link, asked, err := lstater.LstatIfPossible("b")
	require.NoError(t, err)
	assert.True(t, asked)
	assert.NotZero(t, link.Mode()&fs.ModeSymlink)

	followed, err := files.Stat("b")
	require.NoError(t, err)
	assert.True(t, followed.IsDir())
}

func TestALocalDiskAfterItCloses(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	lc := fxtest.NewLifecycle(t)
	disk := diskOn(t, lc, filesystem.NewLocal(filesystem.LocalConfig{Root: dir}))

	lc.RequireStart()
	require.NoError(t, disk.WriteFile("a.txt", []byte("before"), 0o600))

	open, err := disk.Open("a.txt")
	require.NoError(t, err)
	lc.RequireStop()

	got, err := io.ReadAll(open)
	require.NoError(t, err, "a file that's open stays usable")
	assert.Equal(t, "before", string(got))
	require.NoError(t, open.Close())

	lc.RequireStart()
	t.Cleanup(func() { lc.RequireStop() })

	got, err = disk.ReadFile("a.txt")
	require.NoError(t, err)
	assert.Equal(t, "before", string(got), "a second start finds what was there")
}
