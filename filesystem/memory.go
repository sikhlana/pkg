package filesystem

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/afero"
	"github.com/spf13/afero/mem"
	"go.uber.org/fx"
)

// memoryName is the name [ProvideMemory] registers the memory driver under.
const memoryName = "memory"

// Memory is the memory driver: a disk's files are in the process, apart from every other disk's, and gone once the app
// stops. It's for development and tests. It refuses what a directory on a disk would, so code that works on it works
// there, a file's own permissions included, though not those of the directories above it. It holds whatever is written
// to it, without a limit. Build one with [NewMemory].
type Memory struct{}

// ProvideMemory registers [Memory] as the driver memory. No driver is registered unless the app lists one. It takes no
// settings: its section, which an app needn't name, is an empty struct.
func ProvideMemory() fx.Option {
	return ProvideDriver(memoryName, func() func(string, struct{}) *Memory {
		return func(string, struct{}) *Memory { return NewMemory() }
	})
}

// NewMemory returns a [Memory], for [New].
func NewMemory() *Memory {
	return &Memory{}
}

// Open returns an empty filesystem.
func (*Memory) Open(context.Context) (afero.Fs, error) {
	return &memoryFS{files: &afero.MemMapFs{}}, nil
}

// Close does nothing: the files go with the last that refers to them, one still open included.
func (*Memory) Close(context.Context) error {
	return nil
}

// memoryFS is afero's memory filesystem, asked only what a directory on a disk would allow. afero's keeps the files, and
// takes much that a disk refuses: it makes parents that are missing, under a file too, renames a file over a directory,
// and leaves what was in a directory it removes.
type memoryFS struct {
	// mu is held for each call, one on an open file included, so what's checked is still so when it's done.
	mu    sync.Mutex
	files *afero.MemMapFs
}

// Name returns the driver's name.
func (*memoryFS) Name() string {
	return memoryName
}

func (m *memoryFS) Create(name string) (afero.File, error) {
	return m.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

func (m *memoryFS) Open(name string) (afero.File, error) {
	return m.OpenFile(name, os.O_RDONLY, 0)
}

func (m *memoryFS) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	access := flag & (os.O_RDONLY | os.O_WRONLY | os.O_RDWR)
	file := &memoryFile{
		fs: m, name: name, reads: access != os.O_WRONLY, writes: access != os.O_RDONLY, appends: flag&os.O_APPEND != 0,
	}

	data := m.find(name)

	var err error

	if data == nil {
		data, err = m.create(name, flag, perm)
	} else {
		err = file.allowed(data, flag)
	}

	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}

	file.dir = isDir(data)
	file.data = mem.NewFileHandle(data)

	if file.writes && flag&os.O_TRUNC != 0 {
		return file, file.data.Truncate(0)
	}

	return file, nil
}

// create creates the file name, which isn't there, when flag asks for it. m.mu is held.
func (m *memoryFS) create(name string, flag int, perm os.FileMode) (*mem.FileData, error) {
	if flag&os.O_CREATE == 0 {
		return nil, fs.ErrNotExist
	}

	if err := m.checkParent(name); err != nil {
		return nil, err
	}

	if _, err := m.files.OpenFile(name, os.O_RDWR|os.O_CREATE, perm); err != nil {
		return nil, err
	}

	return m.find(name), nil
}

func (m *memoryFS) Mkdir(name string, perm os.FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	err := fs.ErrExist

	if m.find(name) == nil {
		err = m.checkParent(name)
	}

	if err != nil {
		return &fs.PathError{Op: "mkdir", Path: name, Err: err}
	}

	return m.files.Mkdir(name, perm)
}

func (m *memoryFS) MkdirAll(name string, perm os.FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	for i := range len(name) + 1 {
		if i < len(name) && name[i] != '/' {
			continue
		}

		dir := m.find(name[:i])

		if dir == nil {
			if err := m.files.Mkdir(name[:i], perm); err != nil {
				return err
			}
		} else if !isDir(dir) {
			return &fs.PathError{Op: "mkdir", Path: name, Err: syscall.ENOTDIR}
		}
	}

	return nil
}

func (m *memoryFS) Remove(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	data := m.find(name)

	switch {
	case data == nil:
		return &fs.PathError{Op: "remove", Path: name, Err: fs.ErrNotExist}
	case isDir(data) && !isEmpty(data):
		return &fs.PathError{Op: "remove", Path: name, Err: syscall.ENOTEMPTY}
	default:
		return m.files.Remove(name)
	}
}

func (m *memoryFS) RemoveAll(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.files.RemoveAll(name)
}

func (m *memoryFS) Rename(oldname, newname string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.checkRename(oldname, newname); err != nil {
		return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: err}
	}

	return m.files.Rename(oldname, newname)
}

// checkRename returns why a disk would refuse to rename oldname to newname, or nil. m.mu is held.
func (m *memoryFS) checkRename(oldname, newname string) error {
	from, to := m.find(oldname), m.find(newname)

	switch {
	case from == nil:
		return fs.ErrNotExist
	case to != nil && isDir(to):
		return fs.ErrExist // One that's empty or the same too: os replaces no directory.
	case from == to:
		return nil
	case to != nil && isDir(from):
		return syscall.ENOTDIR
	case isDir(from) && isUnder(newname, oldname):
		return syscall.EINVAL
	default:
		return m.checkParent(newname)
	}
}

func (m *memoryFS) Stat(name string) (os.FileInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	data := m.find(name)

	if data == nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
	}

	return infoOf(mem.GetFileInfo(data)), nil
}

func (m *memoryFS) Chmod(name string, mode os.FileMode) error {
	return m.change("chmod", name, func(*mem.FileData) error { return m.files.Chmod(name, mode) })
}

// Chown changes what the file's Sys tells of its owners, where that has them. An owner of -1 is left as it was.
func (m *memoryFS) Chown(name string, uid, gid int) error {
	return m.change("chown", name, func(data *mem.FileData) error {
		if uid != -1 {
			mem.SetUID(data, uid)
		}

		if gid != -1 {
			mem.SetGID(data, gid)
		}

		return nil
	})
}

// Chtimes changes when the file was last modified; when it was last accessed isn't kept. A zero time leaves the one there
// was.
func (m *memoryFS) Chtimes(name string, _, mtime time.Time) error {
	return m.change("chtimes", name, func(data *mem.FileData) error {
		if !mtime.IsZero() {
			mem.SetModTime(data, mtime)
		}

		return nil
	})
}

// change calls apply with what's at name, for the operation op.
func (m *memoryFS) change(op, name string, apply func(data *mem.FileData) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	data := m.find(name)

	if data == nil {
		return &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
	}

	return apply(data)
}

// find returns what's at name, or nil. m.mu is held.
func (m *memoryFS) find(name string) *mem.FileData {
	info, err := m.files.Stat(name)
	if err != nil {
		return nil
	}

	about, _ := info.(*mem.FileInfo) // It's what MemMapFs returns.

	return about.FileData
}

// checkParent returns an error unless name's parent is a directory. m.mu is held.
func (m *memoryFS) checkParent(name string) error {
	parent := m.find(path.Dir(name))

	switch {
	case parent == nil:
		return fs.ErrNotExist
	case !isDir(parent):
		return syscall.ENOTDIR
	default:
		return nil
	}
}

// isDir reports whether data is a directory.
func isDir(data *mem.FileData) bool {
	return mem.GetFileInfo(data).IsDir()
}

// isEmpty reports whether the directory data holds nothing.
func isEmpty(data *mem.FileData) bool {
	held, _ := mem.NewFileHandle(data).Readdir(1) // It fails for a file alone, and at the end.

	return len(held) == 0
}

// isUnder reports whether name is under the directory dir.
func isUnder(name, dir string) bool {
	return len(name) > len(dir) && name[:len(dir)] == dir && name[len(dir)] == '/'
}

// memoryInfo is what was known of a file when it was asked about. afero's follows the file as it changes.
type memoryInfo struct {
	name    string
	size    int64
	mode    os.FileMode
	modTime time.Time
	sys     any
}

// infoOf returns info as it is now.
func infoOf(info os.FileInfo) memoryInfo {
	name := info.Name()

	if name == "" {
		name = root // What os calls the directory a name is relative to.
	}

	return memoryInfo{
		name: name, size: info.Size(), mode: info.Mode(), modTime: info.ModTime(), sys: info.Sys(),
	}
}

func (i memoryInfo) Name() string       { return i.name }
func (i memoryInfo) Size() int64        { return i.size }
func (i memoryInfo) Mode() os.FileMode  { return i.mode }
func (i memoryInfo) ModTime() time.Time { return i.modTime }
func (i memoryInfo) IsDir() bool        { return i.mode.IsDir() }
func (i memoryInfo) Sys() any           { return i.sys }

// memoryFile is an open file or directory of a [memoryFS]. afero's keeps the contents and the position, and doesn't mind
// what the file was opened for, or that it's closed.
type memoryFile struct {
	fs   *memoryFS
	name string

	// dir is whether it's a directory; the others are what it was opened for.
	dir, reads, writes, appends bool

	// fs.mu guards what follows.
	data   *mem.File
	closed bool
}

// allowed returns why a disk would refuse to open data, which is there, as flag says, or nil.
func (f *memoryFile) allowed(data *mem.FileData, flag int) error {
	mode := mem.GetFileInfo(data).Mode()

	switch {
	case flag&os.O_CREATE != 0 && flag&os.O_EXCL != 0:
		return fs.ErrExist
	case mode.IsDir() && (f.writes || flag&(os.O_CREATE|os.O_TRUNC) != 0):
		return syscall.EISDIR
	case f.reads && mode&0o444 == 0, f.writes && mode&0o222 == 0:
		return fs.ErrPermission
	default:
		return nil
	}
}

// Name returns the name the file was opened by.
func (f *memoryFile) Name() string {
	return f.name
}

func (f *memoryFile) Close() error {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()

	if err := f.open("close"); err != nil {
		return err
	}

	f.closed = true // afero's own Close would count as a change to the file.

	return nil
}

func (f *memoryFile) Read(b []byte) (int, error) {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()

	if err := f.ready("read", f.reads); err != nil {
		return 0, err
	}

	n, err := f.data.Read(b)

	return n, atEnd(err)
}

func (f *memoryFile) ReadAt(b []byte, off int64) (int, error) {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()

	if err := f.ready("read", f.reads); err != nil {
		return 0, err
	}

	if off < 0 {
		return 0, f.failed("read", syscall.EINVAL)
	}

	n, err := f.data.ReadAt(b, off)

	return n, atEnd(err)
}

func (f *memoryFile) Write(b []byte) (int, error) {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()

	if err := f.ready("write", f.writes); err != nil {
		return 0, err
	}

	if f.appends {
		if _, err := f.data.Seek(0, io.SeekEnd); err != nil {
			return 0, err
		}
	}

	return f.data.Write(b)
}

// WriteAt fails on a file opened for appending, as an [os.File] does.
func (f *memoryFile) WriteAt(b []byte, off int64) (int, error) {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()

	if err := f.ready("write", f.writes); err != nil {
		return 0, err
	}

	if off < 0 || f.appends {
		return 0, f.failed("write", syscall.EINVAL)
	}

	return f.data.WriteAt(b, off)
}

func (f *memoryFile) WriteString(s string) (int, error) {
	return f.Write([]byte(s))
}

// Seek rewinds a directory's listing when it's given its start, and no other position in it.
func (f *memoryFile) Seek(offset int64, whence int) (int64, error) {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()

	if f.dir && !f.closed && offset == 0 && whence == io.SeekStart {
		return 0, f.data.Open()
	}

	if err := f.ready("seek", true); err != nil {
		return 0, err
	}

	var from int64

	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		from, _ = f.data.Seek(0, io.SeekCurrent) // It fails for a closed file alone.
	case io.SeekEnd:
		from = f.data.Info().Size()
	default:
		return 0, f.failed("seek", syscall.EINVAL)
	}

	if from+offset < 0 {
		return 0, f.failed("seek", syscall.EINVAL)
	}

	return f.data.Seek(from+offset, io.SeekStart)
}

func (f *memoryFile) Truncate(size int64) error {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()

	if err := f.ready("truncate", f.writes); err != nil {
		return err
	}

	if size < 0 {
		return f.failed("truncate", syscall.EINVAL)
	}

	return f.data.Truncate(size)
}

// Sync does nothing: what's written is where it will be.
func (f *memoryFile) Sync() error {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()

	return f.open("sync")
}

func (f *memoryFile) Stat() (os.FileInfo, error) {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()

	if err := f.open("stat"); err != nil {
		return nil, err
	}

	return infoOf(f.data.Info()), nil
}

func (f *memoryFile) Readdir(count int) ([]os.FileInfo, error) {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()

	if err := f.open("readdir"); err != nil {
		return nil, err
	}

	if !f.dir {
		return nil, f.failed("readdir", syscall.ENOTDIR)
	}

	infos, err := f.data.Readdir(count)

	for i, info := range infos {
		infos[i] = infoOf(info)
	}

	return infos, err
}

func (f *memoryFile) Readdirnames(n int) ([]string, error) {
	infos, err := f.Readdir(n)
	names := make([]string, 0, len(infos))

	for _, info := range infos {
		names = append(names, info.Name())
	}

	return names, err
}

// ready returns an error unless the file is open, is no directory, and was opened for the operation op, which allowed
// says. f.fs.mu is held.
func (f *memoryFile) ready(op string, allowed bool) error {
	if err := f.open(op); err != nil {
		return err
	}

	switch {
	case f.dir:
		return f.failed(op, syscall.EISDIR)
	case !allowed:
		return f.failed(op, syscall.EBADF)
	default:
		return nil
	}
}

// open returns an error once the file is closed. f.fs.mu is held.
func (f *memoryFile) open(op string) error {
	if f.closed {
		return f.failed(op, fs.ErrClosed)
	}

	return nil
}

// failed returns err as the failure of the operation op on the file.
func (f *memoryFile) failed(op string, err error) error {
	return &fs.PathError{Op: op, Path: f.name, Err: err}
}

// atEnd returns err, a read's, with io.EOF for the error afero gives past a file's end.
func atEnd(err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return io.EOF
	}

	return err
}
