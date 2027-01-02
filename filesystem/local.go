package filesystem

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"syscall"
	"time"

	"github.com/spf13/afero"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
)

// localName is the name [ProvideLocal] registers the local driver under, and the key of its section.
const localName = "local"

// LocalConfig is a disk's section for the local driver, [Local].
type LocalConfig struct {
	// Root is the directory the disk's files are in. It has to be there as the app starts, and is never created. One with
	// no leading slash is relative to the directory the app runs in.
	Root string `mapstructure:"root" validate:"required"`
}

// Local is the local driver: a disk's files are in a directory, which no name and no symbolic link leads out of, as
// [os.Root] has it. A relative link that stays inside is followed, and an absolute one refused wherever it leads. A new
// file's permissions are kept, less what the process's umask takes away. A file still open when the disk closes stays
// usable until it's closed itself. Build one with [NewLocal].
type Local struct {
	config LocalConfig

	// root is the directory while the driver is open.
	root *os.Root
}

// ProvideLocal registers [Local] as the driver local, over each disk's local section. No driver is registered unless the
// app lists one. A section without a root fails whatever asked for the disk.
func ProvideLocal() fx.Option {
	return drivers.Provide(localName, func() func(string, LocalConfig) (*Local, error) {
		return func(_ string, section LocalConfig) (*Local, error) {
			if err := configvalidator.Validate(&section); err != nil {
				return nil, err
			}

			return NewLocal(section), nil
		}
	})
}

// NewLocal returns a [Local] over the directory c names, for [New]. It looks at nothing until the driver opens.
func NewLocal(c LocalConfig) *Local {
	return &Local{config: c}
}

// Open opens the root. It fails, naming it, when it isn't a directory that's there, so a volume that isn't mounted is
// noticed rather than written beneath.
func (l *Local) Open(context.Context) (afero.Fs, error) {
	root, err := os.OpenRoot(l.config.Root)
	if err != nil {
		return nil, err
	}

	l.root = root

	return localFS{root: root}, nil
}

// Close closes the root.
func (l *Local) Close(context.Context) error {
	return l.root.Close()
}

// localFS is the filesystem under a directory.
type localFS struct{ root *os.Root }

// Name returns the driver's name.
func (localFS) Name() string {
	return localName
}

func (l localFS) Create(name string) (afero.File, error) {
	return l.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

func (l localFS) Open(name string) (afero.File, error) {
	return l.OpenFile(name, os.O_RDONLY, 0)
}

func (l localFS) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	file, err := l.root.OpenFile(name, flag, perm)

	switch {
	case err == nil:
		return localFile{File: file, name: name}, nil
	case flag&os.O_CREATE != 0:
		return nil, err
	default:
		return nil, lookup(err)
	}
}

func (l localFS) Mkdir(name string, perm os.FileMode) error {
	return l.root.Mkdir(name, perm)
}

func (l localFS) MkdirAll(name string, perm os.FileMode) error {
	err := l.root.MkdirAll(name, perm)

	if errors.Is(err, fs.ErrExist) {
		// Whoever makes a file's parents would take it for the file being there.
		return &fs.PathError{Op: "mkdirat", Path: name, Err: syscall.ENOTDIR}
	}

	return err
}

func (l localFS) Remove(name string) error {
	return lookup(l.root.Remove(name))
}

func (l localFS) RemoveAll(name string) error {
	return l.root.RemoveAll(name)
}

func (l localFS) Rename(oldname, newname string) error {
	err := l.root.Rename(oldname, newname)

	if errors.Is(err, syscall.ENOTDIR) {
		// It's also the error for a newname under a file, and for a directory renamed over one.
		if _, _, missing := l.LstatIfPossible(oldname); errors.Is(missing, fs.ErrNotExist) {
			return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: syscall.ENOENT}
		}
	}

	return err
}

func (l localFS) Stat(name string) (os.FileInfo, error) {
	info, err := l.root.Stat(name)

	return info, lookup(err)
}

func (l localFS) Chmod(name string, mode os.FileMode) error {
	return lookup(l.root.Chmod(name, mode))
}

func (l localFS) Chown(name string, uid, gid int) error {
	return lookup(l.root.Chown(name, uid, gid))
}

func (l localFS) Chtimes(name string, atime, mtime time.Time) error {
	return lookup(l.root.Chtimes(name, atime, mtime))
}

// LstatIfPossible describes what's at name, a symbolic link as itself.
func (l localFS) LstatIfPossible(name string) (os.FileInfo, bool, error) {
	info, err := l.root.Lstat(name)

	return info, true, lookup(err)
}

// SymlinkIfPossible makes newname a symbolic link to oldname, which [FS] doesn't pass on: a driver's tests need it.
func (l localFS) SymlinkIfPossible(oldname, newname string) error {
	return l.root.Symlink(oldname, newname)
}

// lookup returns err, which looking up a name gave, as one that matches [fs.ErrNotExist] when a parent in the name is a
// file. Nothing can be there, and the system says only that the parent isn't a directory.
func lookup(err error) error {
	if problem, ok := errors.AsType[*fs.PathError](err); ok && errors.Is(problem.Err, syscall.ENOTDIR) {
		return &fs.PathError{Op: problem.Op, Path: problem.Path, Err: syscall.ENOENT}
	}

	return err
}

// localFile is a file under the root, with every quicker way of copying an [os.File] has.
type localFile struct {
	*os.File

	name string
}

// Name returns the name the file was opened by, where os's returns its full path.
func (f localFile) Name() string {
	return f.name
}
