package filesystem

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/afero"
)

// FS is a disk, which [Disks.Disk] hands out. It's an [afero.Fs], and has afero's functions as methods. It's safe for
// concurrent use; a file it opens needs the care an [os.File] does.
//
// A name is slash-separated and relative to the disk's root. A leading slash, a doubled one and a "." element make no
// difference, and "." and "/" name the root. An empty name, one with a NUL byte and one that leads above the root fail
// with an error matching [fs.ErrInvalid], and so does removing or renaming the root. The name is settled by its text, so
// a/../b is b even where a is a symbolic link.
//
// Errors match [fs.ErrNotExist], [fs.ErrExist], [fs.ErrPermission] and [errors.ErrUnsupported], whichever driver the
// disk is on. Every call fails with [ErrNotStarted] while the disk isn't open. No method takes a context: a call ends by
// itself, when the driver loses what it talks to, or when the app stops.
type FS struct {
	name string

	// files is what the disk's driver opened, or nil while the disk isn't open.
	files atomic.Pointer[afero.Fs]
}

// Name returns the disk's name.
func (f *FS) Name() string {
	return f.name
}

// Create creates the named file, or empties the one that's there, and opens it to read and write. It fails when the
// parent directory isn't there.
func (f *FS) Create(name string) (afero.File, error) {
	files, name, err := f.at("open", name)
	if err != nil {
		return nil, err
	}

	return files.Create(name)
}

// Open opens the named file or directory to read.
func (f *FS) Open(name string) (afero.File, error) {
	files, name, err := f.at("open", name)
	if err != nil {
		return nil, err
	}

	return files.Open(name)
}

// OpenFile opens the named file as flag, the os package's O_ flags, says. A file it creates gets the permission bits of
// perm, whose other bits are ignored; whether they're kept depends on the driver. It fails when the parent directory
// isn't there.
func (f *FS) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	files, name, err := f.at("open", name)
	if err != nil {
		return nil, err
	}

	return files.OpenFile(name, flag, perm.Perm())
}

// Mkdir creates the named directory with the permission bits of perm, whose other bits are ignored. It fails when
// something is there already, and when the parent directory isn't.
func (f *FS) Mkdir(name string, perm os.FileMode) error {
	files, name, err := f.at("mkdir", name)
	if err != nil {
		return err
	}

	return files.Mkdir(name, perm.Perm())
}

// MkdirAll creates the named directory and every missing parent, each with the permission bits of perm, whose other bits
// are ignored. It does nothing when the directory is there already.
func (f *FS) MkdirAll(name string, perm os.FileMode) error {
	files, name, err := f.at("mkdir", name)
	if err != nil {
		return err
	}

	return files.MkdirAll(name, perm.Perm())
}

// Remove removes the named file, or the named directory when it's empty.
func (f *FS) Remove(name string) error {
	files, name, err := f.below("remove", name)
	if err != nil {
		return err
	}

	return files.Remove(name)
}

// RemoveAll removes what's at name and everything under it. It does nothing when nothing is there, and removes a
// symbolic link rather than what it leads to.
func (f *FS) RemoveAll(name string) error {
	files, name, err := f.below("remove", name)
	if err != nil {
		return err
	}

	if err = files.RemoveAll(name); err != nil && !f.nowhere(name) {
		return err
	}

	return nil
}

// Rename moves what's at oldname, a directory with everything in it, to newname. A file there is replaced, with no
// moment at which neither is there, or the call fails as unsupported where the storage has no way to. It fails when a
// directory that holds something is there, and when the parent directory isn't.
func (f *FS) Rename(oldname, newname string) error {
	files, from, err := f.below("rename", oldname)
	if err != nil {
		return err
	}

	_, to, err := f.below("rename", newname)
	if err != nil {
		return err
	}

	return files.Rename(from, to)
}

// Stat describes what's at name, following a symbolic link. What it returns doesn't change when the file does.
func (f *FS) Stat(name string) (os.FileInfo, error) {
	files, name, err := f.at("stat", name)
	if err != nil {
		return nil, err
	}

	return files.Stat(name)
}

// LstatIfPossible describes what's at name, a symbolic link as itself on a driver that can tell one, and reports whether
// the driver was asked that way.
func (f *FS) LstatIfPossible(name string) (os.FileInfo, bool, error) {
	files, name, err := f.at("lstat", name)
	if err != nil {
		return nil, false, err
	}

	if l, ok := files.(afero.Lstater); ok {
		return l.LstatIfPossible(name)
	}

	info, err := files.Stat(name)

	return info, false, err
}

// Chmod changes the mode of what's at name. The driver gets mode whole, its setuid, setgid and sticky bits included, where
// creating something takes the permission bits alone.
func (f *FS) Chmod(name string, mode os.FileMode) error {
	files, name, err := f.at("chmod", name)
	if err != nil {
		return err
	}

	return files.Chmod(name, mode)
}

// Chown changes the numeric user and group that own what's at name.
func (f *FS) Chown(name string, uid, gid int) error {
	files, name, err := f.at("chown", name)
	if err != nil {
		return err
	}

	return files.Chown(name, uid, gid)
}

// Chtimes changes when what's at name was last accessed and modified.
func (f *FS) Chtimes(name string, atime, mtime time.Time) error {
	files, name, err := f.at("chtimes", name)
	if err != nil {
		return err
	}

	return files.Chtimes(name, atime, mtime)
}

// at returns the driver's files, and name as they take it, for the operation op.
func (f *FS) at(op, name string) (afero.Fs, string, error) {
	cleaned, ok := clean(name)

	if !ok {
		return nil, "", &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}

	files := f.files.Load()

	if files == nil {
		return nil, "", &fs.PathError{Op: op, Path: name, Err: ErrNotStarted}
	}

	return *files, cleaned, nil
}

// below is at for an operation the root can't be given to.
func (f *FS) below(op, name string) (afero.Fs, string, error) {
	files, cleaned, err := f.at(op, name)

	if cleaned == root {
		return nil, "", &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}

	return files, cleaned, err
}

// nowhere reports whether nothing can be at name because a parent of it is a file, or isn't there. It asks about the
// parents from the top down, and stops at the first it can't be told about, so a driver that lost its server is asked
// once.
func (f *FS) nowhere(name string) bool {
	name, _ = clean(name) // A name that names nothing comes back empty, with no parents to ask about.

	for i := range len(name) {
		if name[i] != '/' {
			continue
		}

		info, err := f.Stat(name[:i])
		if err != nil {
			return errors.Is(err, fs.ErrNotExist)
		}

		if !info.IsDir() {
			return true
		}
	}

	return false
}

// root is the name a driver gets for a disk's root.
const root = "."

// clean returns name as a driver gets it: relative to the root and in the form [fs.ValidPath] asks for, UTF-8 aside. It
// returns false for a name that's empty, holds a NUL byte, or leads above the root.
func clean(name string) (string, bool) {
	if name == "" || strings.ContainsRune(name, 0) {
		return "", false
	}

	cleaned := path.Clean(strings.TrimLeft(name, "/"))

	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}

	return cleaned, true
}
