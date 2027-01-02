package sshfilesystem

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"syscall"
	"time"

	"github.com/pkg/sftp"
	"github.com/spf13/afero"
)

// maxPath is the longest path sent, in bytes, which is as long as one can be on Linux. A server ends the whole session over
// a request of more than 256 KiB, for everyone using the disk.
const maxPath = 4096

// files is the filesystem under a directory on the server.
type files struct{ link *link }

// with calls do with a connection and the path on the server of what's at name, and returns its error for the operation
// op.
func (f *files) with(op, name string, do func(c *connection, at string) error) error {
	at := path.Join(f.link.root, name)

	if len(at) > maxPath {
		return &fs.PathError{Op: op, Path: name, Err: syscall.ENAMETOOLONG}
	}

	c, err := f.link.connection()
	if err != nil {
		return &fs.PathError{Op: op, Path: name, Err: unreachable(err)}
	}

	return c.explain(op, name, do(c, at))
}

// isRoot reports whether name is the root's.
func (f *files) isRoot(name string) bool {
	return path.Join(f.link.root, name) == f.link.root
}

// unreachable returns err, why connecting to the server failed, as the error of a call that needed it. Without err itself
// in the chain: a known hosts file that isn't there doesn't make a file on the disk one that isn't.
func unreachable(err error) error {
	if errors.Is(err, ErrConnectionLost) {
		return err // The disk has closed.
	}

	return fmt.Errorf("sftp server out of reach: %s", err.Error())
}

// checkRoot connects, and fails unless the root is a directory that's there.
func (f *files) checkRoot() error {
	c, err := f.link.connection()
	if err != nil {
		return err
	}

	info, err := c.sftp.Stat(f.link.root)
	if err != nil {
		return c.explain("stat", f.link.root, err)
	}

	if !info.IsDir() {
		return &fs.PathError{Op: "stat", Path: f.link.root, Err: syscall.ENOTDIR}
	}

	return nil
}

// Name returns the driver's name.
func (*files) Name() string {
	return driverName
}

func (f *files) Create(name string) (afero.File, error) {
	return f.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0)
}

func (f *files) Open(name string) (afero.File, error) {
	return f.OpenFile(name, os.O_RDONLY, 0)
}

// OpenFile opens what's at name. The mode isn't sent: see [Driver]. The protocol has nothing for [os.O_SYNC], and leaving it
// out would have writes return before they're on the server's disk, so it's unsupported.
func (f *files) OpenFile(name string, flag int, _ os.FileMode) (afero.File, error) {
	if flag&os.O_SYNC != 0 {
		return nil, failed("open", name, errors.ErrUnsupported)
	}

	// The root is there from when the disk opens, and nothing puts anything in its place once it has gone.
	if flag&os.O_CREATE != 0 && f.isRoot(name) {
		if flag&os.O_EXCL != 0 {
			return nil, failed("open", name, fs.ErrExist)
		}

		return nil, failed("open", name, syscall.EISDIR)
	}

	var opened afero.File

	err := f.with("open", name, func(c *connection, at string) error {
		reading := flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE) == 0

		// Not every server lets a directory be opened as a file, to be listed.
		if reading {
			info, err := c.sftp.Stat(at)
			if err != nil {
				return c.missing(at, err)
			}

			switch {
			case info.IsDir():
				opened = &directory{conn: c, at: at, name: name}

				return nil
			case info.Mode()&os.ModeNamedPipe != 0:
				// OpenSSH answers one request at a time, and would wait in this one until somebody writes to the pipe.
				return errors.ErrUnsupported
			}
		}

		var remote handle

		ask := func() error {
			var err error

			remote, err = c.sftp.OpenFile(at, flag)

			return err
		}

		var err error

		if flag&os.O_CREATE != 0 && flag&os.O_EXCL != 0 {
			err = c.create(at, ask)
		} else {
			err = ask()
		}

		switch {
		case err == nil:
			opened = newFile(c, remote, name, flag)

			return nil
		case flag&os.O_CREATE == 0:
			return c.missing(at, err)
		default:
			return err
		}
	})
	if err != nil {
		return nil, err
	}

	return opened, nil
}

// Mkdir makes the directory name, and never the root. The mode isn't sent: see [Driver].
func (f *files) Mkdir(name string, _ os.FileMode) error {
	if f.isRoot(name) {
		return failed("mkdir", name, fs.ErrExist)
	}

	return f.with("mkdir", name, func(c *connection, at string) error {
		return c.create(at, func() error { return c.sftp.Mkdir(at) })
	})
}

// MkdirAll makes the directory name and every missing parent below the root, which it never makes.
func (f *files) MkdirAll(name string, _ os.FileMode) error {
	return f.with("mkdir", name, func(c *connection, at string) error {
		if at == f.link.root {
			return nil
		}

		there, err := c.isDir(at)

		if err != nil || there {
			return err
		}

		parents := c.parents(at)

		first, err := firstNotDir(parents, c.isDir)
		if err != nil {
			return err
		}

		for _, dir := range append(parents[first:], at) {
			if err = c.makeDir(dir); err != nil {
				return err
			}
		}

		return nil
	})
}

// makeDir makes the directory at a path on the server, unless another caller has made it first. Its error never says that
// something is there: whoever makes a file's parents would take it for the file.
func (c *connection) makeDir(at string) error {
	err := c.create(at, func() error { return c.sftp.Mkdir(at) })
	if err == nil {
		return nil
	}

	there, statErr := c.isDir(at)

	switch {
	case statErr != nil:
		return statErr
	case there:
		return nil
	case err == fs.ErrExist: //nolint:errorlint // It's bare. What's there is a link that leads nowhere.
		return syscall.ENOTDIR
	default:
		return err
	}
}

// isDir reports whether the directory at is there. It fails when a file is, and when the server doesn't say.
func (c *connection) isDir(at string) (bool, error) {
	info, err := c.sftp.Stat(at)

	switch {
	case err == nil && !info.IsDir():
		return false, syscall.ENOTDIR
	case unknown(err):
		return false, err
	default:
		return err == nil, nil
	}
}

func (f *files) Remove(name string) error {
	return f.with("remove", name, func(c *connection, at string) error {
		return c.missing(at, c.remove(at))
	})
}

// remove removes the file, the symbolic link or the empty directory at a path on the server. When that's refused,
// pkg/sftp goes by what a link leads to, and says that nothing is there for one that leads nowhere.
func (c *connection) remove(at string) error {
	err := c.sftp.Remove(at)

	if bare(err) != fs.ErrNotExist { //nolint:errorlint // It's bare.
		return err
	}

	link, linkErr := c.isLink(at)

	switch {
	case linkErr != nil:
		return linkErr
	case link:
		// It's there, so the server refused, which is all there is to know of its answer.
		return &sftp.StatusError{Code: statusFailure}
	default:
		return err
	}
}

// lstat describes what's at a path on the server, a symbolic link as itself. Asked about a link, ProFTPD describes what it
// leads to, so what's said to be a directory is read as a link before it's taken for one.
func (c *connection) lstat(at string) (os.FileInfo, error) {
	info, err := c.sftp.Lstat(at)

	if err != nil || !info.IsDir() {
		return info, err
	}

	link, err := c.isLink(at)
	if err != nil {
		return nil, err
	}

	if link {
		return linked{FileInfo: info}, nil
	}

	return info, nil
}

// isLink reports whether what's at a path on the server is a symbolic link, by reading it as one. It fails only when the
// server doesn't say.
func (c *connection) isLink(at string) (bool, error) {
	_, err := c.sftp.ReadLink(at)

	if unknown(err) {
		return false, err
	}

	return err == nil, nil
}

// RemoveAll removes what's at name, with everything in it, a symbolic link as itself. What's gone by the time it gets
// there, or was never there, is as good as removed.
func (f *files) RemoveAll(name string) error {
	return f.with("remove", name, func(c *connection, at string) error {
		// Only what the server won't remove by its name can be a directory that holds something.
		refusal := gone(c.remove(at))

		if refusal == nil || lost(refusal) {
			return refusal
		}

		// What a link leads to is never gone into.
		info, err := c.lstat(at)

		switch {
		case unknown(err):
			return err
		case err != nil && gone(err) == nil:
			// It has gone since, unless it's a link that leads nowhere, on a server that looked for what it leads to.
			link, linkErr := c.isLink(at)

			if link {
				return refusal
			}

			return linkErr
		case err != nil, !info.IsDir():
			return refusal
		default:
			return c.removeTree(at, true)
		}
	})
}

// removeTree removes what's at a path on the server, which dir says is a directory or isn't. Inside one it goes by the
// listing, where a link is a link on ProFTPD too. What can't be removed stays, with the directories it's in, and everything
// else goes: the error is the first there was. Only a lost connection ends it.
func (c *connection) removeTree(at string, dir bool) error {
	if !dir {
		return gone(c.remove(at))
	}

	infos, err := c.sftp.ReadDir(at)
	first := gone(err)

	if lost(err) || err != nil && first == nil {
		return first
	}

	for _, info := range infos {
		err = c.removeTree(at+"/"+info.Name(), info.IsDir())

		if lost(err) {
			return err
		}

		if first == nil {
			first = err
		}
	}

	if first != nil {
		return first
	}

	return gone(c.sftp.RemoveDirectory(at))
}

// gone returns err unless it says that nothing is there.
func gone(err error) error {
	if bare(err) == fs.ErrNotExist { //nolint:errorlint // It's bare.
		return nil
	}

	return err
}

// Rename moves what's at oldname to newname, in place of a file there where the server can do that at once. Removing that
// one first would leave a moment, or after a loss for ever, with neither.
func (f *files) Rename(oldname, newname string) error {
	return f.with("rename", oldname, func(c *connection, from string) error {
		to := path.Join(f.link.root, newname)

		if len(to) > maxPath {
			return syscall.ENAMETOOLONG
		}

		rename := c.sftp.Rename

		if c.replaces {
			rename = c.sftp.PosixRename
		}

		err := rename(from, to)

		if err == nil || lost(err) {
			return err
		}

		return c.unmoved(from, to, err)
	})
}

// unmoved returns why the server wouldn't rename from to to, for which it answered err. OpenSSH says that there's no such
// file when it's asked to put a directory in a file's place.
func (c *connection) unmoved(from, to string, err error) error {
	moving, fromErr := c.lstat(from)
	if fromErr != nil {
		return c.missing(from, fromErr)
	}

	there, toErr := c.lstat(to)

	switch {
	case unknown(toErr):
		return toErr
	case toErr != nil:
		return err
	case unexplained(err) && !c.replaces && !moving.IsDir() && !there.IsDir():
		return errors.ErrUnsupported
	case err == fs.ErrNotExist: //nolint:errorlint // It's bare: neither way of renaming puts anything around it.
		return syscall.ENOTDIR
	default:
		return err
	}
}

func (f *files) Stat(name string) (os.FileInfo, error) {
	var info os.FileInfo

	err := f.with("stat", name, func(c *connection, at string) error {
		about, err := c.sftp.Stat(at)
		if err != nil {
			return c.missing(at, err)
		}

		info = described{FileInfo: about, name: path.Base(name)}

		return nil
	})

	return info, err
}

// LstatIfPossible describes what's at name, a symbolic link as itself, but for the root, which is the directory it leads to.
func (f *files) LstatIfPossible(name string) (os.FileInfo, bool, error) {
	if f.isRoot(name) {
		info, err := f.Stat(name)

		return info, true, err
	}

	var info os.FileInfo

	err := f.with("lstat", name, func(c *connection, at string) error {
		about, err := c.lstat(at)
		if err != nil {
			return c.missing(at, err)
		}

		info = described{FileInfo: about, name: path.Base(name)}

		return nil
	})

	return info, true, err
}

func (f *files) Chmod(name string, mode os.FileMode) error {
	return f.with("chmod", name, func(c *connection, at string) error {
		return c.missing(at, c.sftp.Chmod(at, mode))
	})
}

func (f *files) Chown(name string, uid, gid int) error {
	return f.with("chown", name, func(c *connection, at string) error {
		return c.missing(at, c.sftp.Chown(at, uid, gid))
	})
}

// Chtimes changes when what's at name was last accessed and modified. A zero time leaves that one as it is, as
// [os.Chtimes] has it, but for a fraction of a second: the protocol sends both times or neither, in whole seconds of 32 bits.
// So a time before 1970 or after 2106 is unsupported.
func (f *files) Chtimes(name string, atime, mtime time.Time) error {
	return f.with("chtimes", name, func(c *connection, at string) error {
		for _, to := range []time.Time{atime, mtime} {
			if !to.IsZero() && (to.Unix() < 0 || to.Unix() > math.MaxUint32) {
				return errors.ErrUnsupported
			}
		}

		if atime.IsZero() || mtime.IsZero() {
			// Both are sent, or neither.
			info, err := c.sftp.Stat(at)

			if err != nil || atime.IsZero() && mtime.IsZero() {
				return c.missing(at, err)
			}

			about := info.Sys().(*sftp.FileStat) //nolint:errcheck // pkg/sftp gives no other.

			if atime.IsZero() {
				atime = time.Unix(int64(about.Atime), 0)
			} else {
				mtime = about.ModTime()
			}
		}

		return c.missing(at, c.sftp.Chtimes(at, atime, mtime))
	})
}

// SymlinkIfPossible makes newname a symbolic link to oldname, which [filesystem.FS] doesn't pass on: a driver's tests need
// it.
func (f *files) SymlinkIfPossible(oldname, newname string) error {
	return f.with("symlink", newname, func(c *connection, at string) error {
		return c.sftp.Symlink(oldname, at)
	})
}

// described is what's known of a file, under the name the disk has for it.
type described struct {
	os.FileInfo

	name string
}

// Name returns the last element of the name.
func (d described) Name() string {
	return d.name
}

// linked is a symbolic link, by what the server said of the directory it leads to.
type linked struct{ os.FileInfo }

// Mode returns a link's mode, whose permissions say nothing.
func (linked) Mode() os.FileMode {
	return os.ModeSymlink | os.ModePerm
}

// IsDir reports that it isn't a directory.
func (linked) IsDir() bool {
	return false
}
