package filesystemtest_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/afero"

	"go.saifmahmud.name/pkg/filesystem"
)

var errBroken = errors.New("broken")

// altered is a driver whose filesystem is another's, changed.
type altered struct {
	filesystem.Driver

	change func(files afero.Fs) afero.Fs
}

func (a altered) Open(ctx context.Context) (afero.Fs, error) {
	files, err := a.Driver.Open(ctx)
	if err != nil {
		return nil, err
	}

	return a.change(files), nil
}

// memoryWith returns what makes memory drivers with a filesystem that change gives.
func memoryWith(change func(files afero.Fs) afero.Fs) func(t *testing.T) filesystem.Driver {
	return func(*testing.T) filesystem.Driver { return altered{Driver: filesystem.NewMemory(), change: change} }
}

// newLocal returns a local driver over a directory of its own.
func newLocal(t *testing.T) filesystem.Driver {
	t.Helper()

	return filesystem.NewLocal(filesystem.LocalConfig{Root: t.TempDir()})
}

// calls are a filesystem's calls that a test replaces; the others are the filesystem's own.
type calls struct {
	afero.Fs

	// before is called ahead of each call, when it's set.
	before func()

	openFile  func(name string, flag int, perm os.FileMode) (afero.File, error)
	mkdir     func(name string, perm os.FileMode) error
	mkdirAll  func(name string, perm os.FileMode) error
	remove    func(name string) error
	removeAll func(name string) error
	rename    func(oldname, newname string) error
	stat      func(name string) (os.FileInfo, error)
	chmod     func(name string, mode os.FileMode) error
	chown     func(name string, uid, gid int) error
	chtimes   func(name string, atime, mtime time.Time) error
}

// isThere reports whether files has something at name.
func isThere(files afero.Fs, name string) bool {
	_, err := files.Stat(name)

	return err == nil
}

// openedWith returns files with each file it opens changed.
func openedWith(files afero.Fs, change func(file afero.File, flag int) afero.File) *calls {
	return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
		file, err := files.OpenFile(name, flag, perm)
		if err != nil {
			return nil, err
		}

		return change(file, flag), nil
	}}
}

// wait calls before, when it's set.
func (c *calls) wait() {
	if c.before != nil {
		c.before()
	}
}

func (c *calls) Create(name string) (afero.File, error) {
	return c.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

func (c *calls) Open(name string) (afero.File, error) { return c.OpenFile(name, os.O_RDONLY, 0) }

func (c *calls) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	c.wait()

	if c.openFile != nil {
		return c.openFile(name, flag, perm)
	}

	return c.Fs.OpenFile(name, flag, perm)
}

func (c *calls) Mkdir(name string, perm os.FileMode) error {
	c.wait()

	if c.mkdir != nil {
		return c.mkdir(name, perm)
	}

	return c.Fs.Mkdir(name, perm)
}

func (c *calls) MkdirAll(name string, perm os.FileMode) error {
	c.wait()

	if c.mkdirAll != nil {
		return c.mkdirAll(name, perm)
	}

	return c.Fs.MkdirAll(name, perm)
}

func (c *calls) Remove(name string) error {
	c.wait()

	if c.remove != nil {
		return c.remove(name)
	}

	return c.Fs.Remove(name)
}

func (c *calls) RemoveAll(name string) error {
	c.wait()

	if c.removeAll != nil {
		return c.removeAll(name)
	}

	return c.Fs.RemoveAll(name)
}

func (c *calls) Rename(oldname, newname string) error {
	c.wait()

	if c.rename != nil {
		return c.rename(oldname, newname)
	}

	return c.Fs.Rename(oldname, newname)
}

func (c *calls) Stat(name string) (os.FileInfo, error) {
	c.wait()

	if c.stat != nil {
		return c.stat(name)
	}

	return c.Fs.Stat(name)
}

func (c *calls) Chmod(name string, mode os.FileMode) error {
	c.wait()

	if c.chmod != nil {
		return c.chmod(name, mode)
	}

	return c.Fs.Chmod(name, mode)
}

func (c *calls) Chown(name string, uid, gid int) error {
	c.wait()

	if c.chown != nil {
		return c.chown(name, uid, gid)
	}

	return c.Fs.Chown(name, uid, gid)
}

func (c *calls) Chtimes(name string, atime, mtime time.Time) error {
	c.wait()

	if c.chtimes != nil {
		return c.chtimes(name, atime, mtime)
	}

	return c.Fs.Chtimes(name, atime, mtime)
}

// fileCalls are a file's calls that a test replaces; the others are the file's own.
type fileCalls struct {
	afero.File

	// before is called ahead of each call, when it's set.
	before func()

	name     string
	read     func(b []byte) (int, error)
	readAt   func(b []byte, off int64) (int, error)
	seek     func(offset int64, whence int) (int64, error)
	write    func(b []byte) (int, error)
	writeAt  func(b []byte, off int64) (int, error)
	truncate func(size int64) error
	sync     func() error
	stat     func() (os.FileInfo, error)
	readdir  func(n int) ([]os.FileInfo, error)
	names    func(n int) ([]string, error)
}

// wait calls before, when it's set.
func (f *fileCalls) wait() {
	if f.before != nil {
		f.before()
	}
}

func (f *fileCalls) ReadAt(b []byte, off int64) (int, error) {
	f.wait()

	if f.readAt != nil {
		return f.readAt(b, off)
	}

	return f.File.ReadAt(b, off)
}

func (f *fileCalls) Stat() (os.FileInfo, error) {
	f.wait()

	if f.stat != nil {
		return f.stat()
	}

	return f.File.Stat()
}

func (f *fileCalls) Close() error {
	return f.File.Close()
}

func (f *fileCalls) Name() string {
	if f.name != "" {
		return f.name
	}

	return f.File.Name()
}

func (f *fileCalls) Read(b []byte) (int, error) {
	f.wait()

	if f.read != nil {
		return f.read(b)
	}

	return f.File.Read(b)
}

func (f *fileCalls) Seek(offset int64, whence int) (int64, error) {
	f.wait()

	if f.seek != nil {
		return f.seek(offset, whence)
	}

	return f.File.Seek(offset, whence)
}

func (f *fileCalls) Write(b []byte) (int, error) {
	f.wait()

	if f.write != nil {
		return f.write(b)
	}

	return f.File.Write(b)
}

func (f *fileCalls) WriteString(s string) (int, error) { return f.Write([]byte(s)) }

func (f *fileCalls) WriteAt(b []byte, off int64) (int, error) {
	f.wait()

	if f.writeAt != nil {
		return f.writeAt(b, off)
	}

	return f.File.WriteAt(b, off)
}

func (f *fileCalls) Truncate(size int64) error {
	f.wait()

	if f.truncate != nil {
		return f.truncate(size)
	}

	return f.File.Truncate(size)
}

func (f *fileCalls) Sync() error {
	f.wait()

	if f.sync != nil {
		return f.sync()
	}

	return f.File.Sync()
}

func (f *fileCalls) Readdir(n int) ([]os.FileInfo, error) {
	f.wait()

	if f.readdir != nil {
		return f.readdir(n)
	}

	return f.File.Readdir(n)
}

func (f *fileCalls) Readdirnames(n int) ([]string, error) {
	f.wait()

	if f.names != nil {
		return f.names(n)
	}

	infos, err := f.Readdir(n)
	names := make([]string, 0, len(infos))

	for _, info := range infos {
		names = append(names, info.Name())
	}

	return names, err
}

// quickCopy is a file with a quicker way of being copied that takes a failure of the writer for the end.
type quickCopy struct{ afero.File }

func (q quickCopy) WriteTo(w io.Writer) (int64, error) {
	n, _ := io.Copy(w, struct{ io.Reader }{q.File})

	return n, nil
}

// quickFill is a file with a quicker way of being copied to that takes a failure of the reader for its end.
type quickFill struct{ afero.File }

func (q quickFill) ReadFrom(r io.Reader) (int64, error) {
	n, _ := io.Copy(struct{ io.Writer }{q.File}, r)

	return n, nil
}

// startOver is a file with a quicker way of being copied to that writes from its start, wherever the file is.
type startOver struct{ afero.File }

func (o startOver) ReadFrom(r io.Reader) (int64, error) {
	if _, err := o.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}

	return io.Copy(struct{ io.Writer }{o.File}, r)
}

// quickDrop is a file with a quicker way of being copied to that keeps nothing.
type quickDrop struct{ afero.File }

func (quickDrop) ReadFrom(r io.Reader) (int64, error) { return io.Copy(io.Discard, r) }

// emptyCopy is a file with a quicker way of being copied that copies nothing.
type emptyCopy struct{ afero.File }

func (emptyCopy) WriteTo(io.Writer) (int64, error) { return 0, nil }

// endlessCopy is a file with a quicker way of being copied that doesn't end until what it writes to fails.
type endlessCopy struct{ afero.File }

func (endlessCopy) WriteTo(w io.Writer) (int64, error) {
	part, all := make([]byte, 64<<10), int64(0)

	for {
		n, err := w.Write(part)
		all += int64(n)

		if err != nil {
			return all, err
		}
	}
}

// wholeEntries is a directory whose ReadDir gives everything in it, however much is asked for, along with its end.
type wholeEntries struct{ afero.File }

func (w wholeEntries) ReadDir(n int) ([]fs.DirEntry, error) {
	infos, err := w.Readdir(-1)
	entries := make([]fs.DirEntry, 0, len(infos))

	for _, info := range infos {
		entries = append(entries, fs.FileInfoToDirEntry(info))
	}

	if err == nil && n > 0 {
		err = io.EOF
	}

	return entries, err
}

// inTurn calls do with file at the offset off, and then puts it back where it was, as a file without calls of its own for
// offsets might. Another call can come in between, as it does while a server answers.
func inTurn(file afero.File, off int64, do func() (int, error)) (int, error) {
	was, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}

	if off < 0 {
		return 0, errBroken
	}

	if _, err = file.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}

	runtime.Gosched()

	n, err := do()

	if _, seekErr := file.Seek(was, io.SeekStart); seekErr != nil {
		return n, seekErr
	}

	return n, err
}

// flatInfo is what's known of a file, with a mode of permissions alone.
type flatInfo struct{ os.FileInfo }

func (f flatInfo) Mode() fs.FileMode { return f.FileInfo.Mode().Perm() }

// liveInfo is what's known of a file, with the size it has when it's asked.
type liveInfo struct {
	os.FileInfo

	files afero.Fs
	name  string
}

func (l liveInfo) Size() int64 {
	info, err := l.files.Stat(l.name)
	if err != nil {
		return l.FileInfo.Size()
	}

	return info.Size()
}

// liveMode is what's known of a file, with the mode it has when it's asked, and the size it had.
type liveMode struct{ liveInfo }

func (l liveMode) Size() int64 { return l.FileInfo.Size() }

func (l liveMode) Mode() fs.FileMode {
	info, err := l.files.Stat(l.name)
	if err != nil {
		return l.FileInfo.Mode()
	}

	return info.Mode()
}

// withMode is what's known of a file, with another mode.
type withMode struct {
	os.FileInfo

	mode fs.FileMode
}

func (w withMode) Mode() fs.FileMode { return w.mode }

// timeless is what's known of a file but for when it changed.
type timeless struct{ os.FileInfo }

func (timeless) ModTime() time.Time { return time.Time{} }

// locking is a driver that holds something while it's open, which it keeps when it's closed on a context that has ended.
type locking struct {
	filesystem.Driver

	held *atomic.Bool
}

func (l locking) Open(ctx context.Context) (afero.Fs, error) {
	if l.held.Swap(true) {
		return nil, errBroken
	}

	return l.Driver.Open(ctx)
}

func (l locking) Close(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	l.held.Store(false)

	return l.Driver.Close(ctx)
}

// hanging is a driver whose opening of a missing file never returns, and whose Close calls closing first, with whether one
// is waiting.
type hanging struct {
	filesystem.Driver

	hung    *atomic.Bool
	closing func(hung bool)
}

// hangingAnd returns what makes [hanging] drivers in memory that call closing when they're closed.
func hangingAnd(closing func(hung bool)) func(t *testing.T) filesystem.Driver {
	return func(*testing.T) filesystem.Driver {
		return hanging{Driver: filesystem.NewMemory(), hung: new(atomic.Bool), closing: closing}
	}
}

func (h hanging) Open(ctx context.Context) (afero.Fs, error) {
	files, err := h.Driver.Open(ctx)
	if err != nil {
		return nil, err
	}

	return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
		if name == "missing" {
			h.hung.Store(true)

			select {}
		}

		return files.OpenFile(name, flag, perm)
	}}, nil
}

func (h hanging) Close(ctx context.Context) error {
	h.closing(h.hung.Load())

	return h.Driver.Close(ctx)
}

// tied is a driver that keeps the context it was opened with.
type tied struct{ filesystem.Driver }

func (d tied) Open(ctx context.Context) (afero.Fs, error) {
	files, err := d.Driver.Open(ctx)
	if err != nil {
		return nil, err
	}

	// The suite walks the disk before anything else.
	return &calls{
		Fs: files,
		openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}

			return files.OpenFile(name, flag, perm)
		},
	}, nil
}

// once is a driver that opens once.
type once struct {
	filesystem.Driver

	opened *atomic.Bool
}

func (o once) Open(ctx context.Context) (afero.Fs, error) {
	if o.opened.Swap(true) {
		return nil, errBroken
	}

	return o.Driver.Open(ctx)
}

// followed is a local driver's filesystem that follows a link when it's asked about the link itself.
type followed struct {
	afero.Fs
	afero.Linker
}

func (f followed) LstatIfPossible(name string) (os.FileInfo, bool, error) {
	info, err := f.Stat(name)

	return info, false, err
}

// linked is a local driver's filesystem that removes its own way.
type linked struct {
	afero.Fs
	afero.Linker
	afero.Lstater

	remove func(name string) error
}

func (l linked) Remove(name string) error { return l.remove(name) }

// onLocal returns what makes local drivers with a filesystem that change gives.
func onLocal(change func(files afero.Fs) afero.Fs) func(t *testing.T) filesystem.Driver {
	return func(t *testing.T) filesystem.Driver {
		t.Helper()

		return altered{Driver: newLocal(t), change: change}
	}
}
