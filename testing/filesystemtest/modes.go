package filesystemtest

import (
	"errors"
	"io/fs"
	"os"
	"reflect"
	"syscall"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
)

// onlyPermissionsCount checks that a mode read from another file can be passed on, and that it's for a new file alone.
func (s *subject) onlyPermissionsCount() {
	other := s.another()
	other.write("dir/a.txt", alpha)

	dir, file := other.describe(aDir).Mode(), other.describe("dir/a.txt").Mode()

	s.must("making a directory with another's mode", func() error { return s.Mkdir("one", dir) })
	s.must("making directories with another's mode", func() error { return s.MkdirAll("two/three", dir|fs.ModeSticky) })
	s.must("creating a file with another's mode", func() error {
		created, err := s.OpenFile("one/a.txt", newFile, file|fs.ModeSetuid)
		if err != nil {
			return err
		}

		return created.Close()
	})

	for name, kind := range map[string]fs.FileMode{"one": fs.ModeDir, "two/three": fs.ModeDir, "one/a.txt": 0} {
		info := s.describe(name)
		besides := info.Mode() &^ fs.ModePerm

		// A system can give a directory the setgid bit of the one it's made in. The suite gave it none.
		if info.IsDir() {
			besides &^= fs.ModeSetgid
		}

		require.Equal(s.t, kind, besides, "what %s is, besides its permissions: %v", name, info.Mode())
		require.Equal(s.t, kind.IsDir(), info.IsDir(), name)
	}

	fileBefore, dirBefore := s.describe("one/a.txt").Mode(), s.describe("one").Mode()

	for what, open := range map[string]func() (afero.File, error){
		"Open":                      func() (afero.File, error) { return s.Open("one/a.txt") },
		"Create":                    func() (afero.File, error) { return s.Create("one/a.txt") },
		"OpenFile":                  func() (afero.File, error) { return s.OpenFile("one/a.txt", os.O_RDONLY, 0o777) },
		"OpenFile, to create it":    func() (afero.File, error) { return s.OpenFile("one/a.txt", os.O_RDWR|os.O_CREATE, 0o777) },
		"OpenFile, to empty it too": func() (afero.File, error) { return s.OpenFile("one/a.txt", newFile, 0o777) },
	} {
		s.openAs("opening a file that's there with "+what, "one/a.txt", func(string) (afero.File, error) { return open() }).
			closes()
		require.Equal(
			s.t,
			fileBefore,
			s.describe("one/a.txt").Mode(),
			"opening a file that's there leaves its mode: %s",
			what,
		)
	}

	s.must("making a directory that's there, with its parents", func() error { return s.MkdirAll("one", 0o700) })
	require.Equal(s.t, dirBefore, s.describe("one").Mode(), "making a directory that's there leaves its mode")
}

// modeChanges checks changing a mode, which not every storage can do. A change is given whole, its special bits included.
func (s *subject) modeChanges() {
	s.write(aFile, alpha)
	s.mkdir(aDir)

	for _, mode := range []os.FileMode{0o600, 0o644} {
		if s.supports("changing modes", func() error { return s.Chmod(aFile, mode) }) {
			require.Equal(s.t, mode, s.describe(aFile).Mode(), "the mode the file was given")
		}

		mode |= 0o100

		if s.supports("changing a directory's mode", func() error { return s.Chmod(aDir, mode) }) {
			require.Equal(s.t, fs.ModeDir|mode, s.describe(aDir).Mode(), "the mode the directory was given")
		}
	}

	// On a directory, since a system may keep these bits of a file's for its administrator.
	const mode = 0o755 | fs.ModeSticky

	if s.supports("changing the special bits of a mode", func() error { return s.Chmod(aDir, mode) }) {
		require.Equal(s.t, fs.ModeDir|mode, s.describe(aDir).Mode(), "the mode the directory was given")
	}

	// What's known of a directory says that it is one, and its mode can be given back as it is.
	before := s.describe(aDir).Mode()

	if s.supports("changing a directory's mode", func() error { return s.Chmod(aDir, before) }) {
		require.Equal(s.t, before, s.describe(aDir).Mode(), "the mode the directory had, given back")
	}

	s.holds(aFile, alpha)
}

// longAgo is the time the suite gives a file, in whole seconds, as some storage keeps it.
func longAgo() time.Time {
	return time.Date(2020, time.February, 3, 4, 5, 6, 0, time.UTC)
}

// timesChange checks changing when a file was modified, which not every storage can do.
func (s *subject) timesChange() {
	s.write(aFile, alpha)
	s.mkdir(aDir)

	read := longAgo().Add(time.Hour) // A time of its own, or whichever of the two was kept would do.

	if s.supports("changing times", func() error { return s.Chtimes(aFile, read, longAgo()) }) {
		require.Equal(s.t, longAgo(), s.describe(aFile).ModTime().UTC(), "when the file was modified")
	}

	if s.supports("changing a directory's times", func() error { return s.Chtimes(aDir, read, longAgo()) }) {
		require.Equal(s.t, longAgo(), s.describe(aDir).ModTime().UTC(), "when the directory was modified")
	}
}

// ownersChange checks changing an owner, which not every storage can do, and which a system may not let the suite's user
// do.
func (s *subject) ownersChange() {
	s.write(aFile, alpha)
	s.mkdir(aDir)

	s.ownersChangeOf(aFile, "changing owners")
	s.ownersChangeOf(aDir, "changing a directory's owners")
}

// ownersChangeOf checks changing the owners of what's at name, which the output calls what.
func (s *subject) ownersChangeOf(name, what string) {
	want := owners{user: 12345, group: 12346}
	err := s.call(what, func() error { return s.Chown(name, want.user, want.group) })

	if errors.Is(err, fs.ErrPermission) {
		s.t.Logf("not permitted: %s, which the suite's user may not do: %v", what, err)

		return
	}

	// What Linux answers in a user namespace that has no such IDs.
	if errors.Is(err, syscall.EINVAL) {
		s.t.Logf("not checked: %s, which the system can't do for the IDs the suite gives: %v", what, err)

		return
	}

	if !s.supports(what, func() error { return err }) {
		return
	}

	got, told := ownersOf(s.describe(name))

	if !told {
		s.t.Logf("not checked: %s, which the driver tells nothing of", what)

		return
	}

	require.Equal(s.t, want, got, "the owners %s was given", name)
}

// owners are the numeric user and group that own a file.
type owners struct{ user, group int }

// ownersOf returns what info tells of a file's owners through its Sys, which has them under the names syscall.Stat_t or
// an SFTP client gives them, and false when it tells nothing.
func ownersOf(info os.FileInfo) (owners, bool) {
	sys := reflect.Indirect(reflect.ValueOf(info.Sys()))

	if sys.Kind() != reflect.Struct {
		return owners{}, false
	}

	id := func(names ...string) (int, bool) {
		for _, name := range names {
			if field := sys.FieldByName(name); field.IsValid() && field.CanUint() {
				return int(field.Uint()), true //nolint:gosec // An ID fits.
			}
		}

		return 0, false
	}

	user, hasUser := id("Uid", "UID")
	group, hasGroup := id("Gid", "GID")

	return owners{user: user, group: group}, hasUser && hasGroup
}
