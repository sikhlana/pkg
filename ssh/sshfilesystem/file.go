package sshfilesystem

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
)

// file is an open file on the server. It reads ahead, and keeps its own position, so pkg/sftp's is never used. It's lost
// with the connection it was opened on.
//
// It has no WriteTo. pkg/sftp's holds the file for as long as the copy takes, so a writer that waits, or that uses the file
// itself, would never end.
type file struct {
	conn   *connection
	remote handle
	name   string

	// reads, writes and appends are what it was opened for.
	reads, writes, appends bool

	closed atomic.Bool

	// mu is held for each call that reads or writes at the position, and guards it and inOrder.
	mu      sync.Mutex
	at      int64
	inOrder ahead

	// offsets guards byOffset, which reads that go on from each other by their offset share. One that comes while another
	// is waiting goes straight to the server.
	offsets  sync.Mutex
	byOffset ahead

	// changes counts how often the file has been changed through this handle, and holds what both of the above have room
	// for, in bytes.
	changes, holds atomic.Int64
}

// newFile returns the file remote, which was opened on c as flag says, under the name the disk was given.
func newFile(c *connection, remote handle, name string, flag int) *file {
	access := flag & (os.O_RDONLY | os.O_WRONLY | os.O_RDWR)

	return &file{
		conn:    c,
		remote:  remote,
		name:    name,
		reads:   access != os.O_WRONLY,
		writes:  access != os.O_RDONLY,
		appends: flag&os.O_APPEND != 0,
	}
}

// failed returns err, what the caller did wrong, for the operation op.
func failed(op, name string, err error) error {
	return &fs.PathError{Op: op, Path: name, Err: err}
}

// Name returns the name the file was opened by.
func (f *file) Name() string {
	return f.name
}

// usable returns why the file can't be used for op, which it was opened for when may is true, and nil when it can. What a
// call sends finds out by itself that the connection is lost. One that sends nothing, as when it's refused here, looks.
func (f *file) usable(op string, may, sends bool) error {
	if f.closed.Load() {
		return failed(op, f.name, fs.ErrClosed)
	}

	if !may || !sends {
		if err := f.conn.ended(); err != nil {
			return failed(op, f.name, err)
		}
	}

	if !may {
		return failed(op, f.name, syscall.EBADF)
	}

	return nil
}

func (f *file) Read(b []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	// What arrived before a loss comes before it.
	if err := f.usable("read", f.reads, len(b) > 0 || len(f.inOrder.held) > 0); err != nil {
		return 0, err
	}

	if len(b) == 0 {
		return 0, nil
	}

	n, err := f.inOrder.read(f, b, f.at)
	f.at += int64(n)

	return n, err
}

// ReadAt can be called from several goroutines at once.
func (f *file) ReadAt(b []byte, off int64) (int, error) {
	if err := f.usable("read", f.reads, len(b) > 0 && off >= 0); err != nil {
		return 0, err
	}

	switch {
	case off < 0:
		return 0, failed("read", f.name, fs.ErrInvalid)
	case len(b) == 0:
		return 0, nil
	}

	if !f.offsets.TryLock() {
		return f.fetch(b, off)
	}

	defer f.offsets.Unlock()

	return f.byOffset.readAt(f, b, off)
}

// Write writes b where the file is, or to the end of what it holds by then when it was opened to append. A server that
// knows of appending puts it there whatever it's told, so nobody's write is lost. On one that doesn't, two clients that
// append at once can overwrite each other.
func (f *file) Write(b []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.usable("write", f.writes, len(b) > 0); err != nil {
		return 0, err
	}

	if len(b) == 0 {
		return 0, nil
	}

	if f.appends {
		info, err := f.remote.Stat()
		if err != nil {
			return 0, f.conn.explain("write", f.name, err)
		}

		f.at = info.Size()
	}

	f.inOrder.drop(f) // Any other write has what it holds dropped by the next read.

	n, err := f.writeAt(b, f.at)
	f.at += int64(n)

	return n, err
}

func (f *file) WriteString(s string) (int, error) {
	return f.Write([]byte(s))
}

// WriteAt can be called from several goroutines at once, for parts that don't overlap. It fails on a file opened to
// append, as an [os.File]'s does.
func (f *file) WriteAt(b []byte, off int64) (int, error) {
	if err := f.usable("write", f.writes, len(b) > 0 && off >= 0 && !f.appends); err != nil {
		return 0, err
	}

	switch {
	case off < 0, f.appends:
		return 0, failed("write", f.name, fs.ErrInvalid)
	case len(b) == 0:
		return 0, nil
	}

	return f.writeAt(b, off)
}

// writeAt writes b at off, a request at a time: of several sent together one can fail, and leave a hole in a file that
// looks whole.
func (f *file) writeAt(b []byte, off int64) (int, error) {
	// What's read while it's on the way may be from before.
	f.changes.Add(1)
	defer f.changes.Add(1)

	n, err := f.remote.WriteAt(b, off)

	return n, f.conn.explain("write", f.name, err)
}

// ReadFrom copies r to the file, 32 KiB at a time however little r gives at once, since each write is a round trip. An
// error of r's comes back as it is.
func (f *file) ReadFrom(r io.Reader) (int64, error) {
	if err := f.usable("write", f.writes, false); err != nil {
		return 0, err
	}

	b := make([]byte, chunk)
	written := int64(0)

	for {
		filled := 0

		var readErr error

		for filled < len(b) && readErr == nil {
			var n int

			n, readErr = r.Read(b[filled:])
			filled += n
		}

		n, err := f.Write(b[:filled])
		written += int64(n)

		switch {
		case err != nil:
			return written, err
		case readErr == io.EOF:
			return written, nil
		case readErr != nil:
			return written, readErr
		}
	}
}

// Seek moves the file, which costs a round trip only from its end, and keeps what was read ahead past there.
func (f *file) Seek(offset int64, whence int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.usable("seek", true, false); err != nil {
		return 0, err
	}

	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += f.at
	case io.SeekEnd:
		info, err := f.remote.Stat()
		if err != nil {
			return 0, f.conn.explain("seek", f.name, err)
		}

		offset += info.Size()
	default:
		return 0, failed("seek", f.name, fs.ErrInvalid)
	}

	if offset < 0 {
		return 0, failed("seek", f.name, fs.ErrInvalid)
	}

	f.inOrder.moveTo(f, offset)
	f.at = offset

	return offset, nil
}

func (f *file) Truncate(size int64) error {
	if err := f.usable("truncate", f.writes, size >= 0); err != nil {
		return err
	}

	if size < 0 {
		return failed("truncate", f.name, fs.ErrInvalid)
	}

	f.changes.Add(1)
	defer f.changes.Add(1)

	return f.conn.explain("truncate", f.name, f.remote.Truncate(size))
}

// Sync has the server put what was written on its disk, where it can be asked to.
func (f *file) Sync() error {
	// pkg/sftp sends nothing to a server that has no extension for it.
	if err := f.usable("sync", true, false); err != nil {
		return err
	}

	return f.conn.explain("sync", f.name, f.remote.Sync())
}

func (f *file) Stat() (os.FileInfo, error) {
	info, err := f.remote.Stat()
	if err != nil {
		return nil, f.conn.explain("stat", f.name, err)
	}

	return described{FileInfo: info, name: path.Base(f.name)}, nil
}

func (f *file) Readdir(int) ([]os.FileInfo, error) {
	if err := f.usable("readdir", true, false); err != nil {
		return nil, err
	}

	return nil, failed("readdir", f.name, syscall.ENOTDIR)
}

func (f *file) Readdirnames(n int) ([]string, error) {
	_, err := f.Readdir(n)

	return nil, err
}

// Close closes the file on the server, once a read or a write that's waiting is done, and drops what was read ahead.
func (f *file) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.offsets.Lock()
	defer f.offsets.Unlock()

	f.inOrder.drop(f)
	f.byOffset.drop(f)
	f.closed.Store(true)

	return f.conn.explain("close", f.name, f.remote.Close())
}

// directory is an open directory, which the server knows nothing of until it's listed. It's lost with the connection it
// was opened on.
type directory struct {
	conn     *connection
	at, name string

	closed atomic.Bool

	// mu guards what follows.
	mu sync.Mutex

	// listed is whether the server has been asked, and left what it listed that hasn't been given out.
	listed bool
	left   []os.FileInfo
}

// usable returns why nothing more can be done with the directory for op, and nil when it can.
func (d *directory) usable(op string) error {
	if d.closed.Load() {
		return failed(op, d.name, fs.ErrClosed)
	}

	if err := d.conn.ended(); err != nil {
		return failed(op, d.name, err)
	}

	return nil
}

// refuse returns why op fails on a directory, which is a file's alone.
func (d *directory) refuse(op string) error {
	if err := d.usable(op); err != nil {
		return err
	}

	return failed(op, d.name, syscall.EISDIR)
}

// Name returns the name the directory was opened by.
func (d *directory) Name() string {
	return d.name
}

// Readdir gives the next n of what's in the directory, or all that's left when n isn't a number of entries. The server is
// asked for the whole listing by the first. What it gives is the caller's, to append to as well.
func (d *directory) Readdir(n int) ([]os.FileInfo, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.closed.Load() {
		return nil, failed("readdir", d.name, fs.ErrClosed)
	}

	if !d.listed {
		infos, err := d.conn.sftp.ReadDir(d.at)
		if err != nil {
			return nil, d.conn.explain("readdir", d.name, err)
		}

		d.listed, d.left = true, infos
	}

	if n <= 0 {
		n = len(d.left)
	} else if len(d.left) == 0 {
		return nil, io.EOF
	}

	given := slices.Clip(d.left[:min(n, len(d.left))])
	d.left = d.left[len(given):]

	return given, nil
}

func (d *directory) Readdirnames(n int) ([]string, error) {
	infos, err := d.Readdir(n)
	names := make([]string, 0, len(infos))

	for _, info := range infos {
		names = append(names, info.Name())
	}

	return names, err
}

// Seek starts the listing again when it's given its start, and takes no other position in it.
func (d *directory) Seek(offset int64, whence int) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if offset != 0 || whence != io.SeekStart {
		return 0, d.refuse("seek")
	}

	if err := d.usable("seek"); err != nil {
		return 0, err
	}

	d.listed, d.left = false, nil

	return 0, nil
}

func (d *directory) Stat() (os.FileInfo, error) {
	if d.closed.Load() {
		return nil, failed("stat", d.name, fs.ErrClosed)
	}

	info, err := d.conn.sftp.Stat(d.at)
	if err != nil {
		return nil, d.conn.explain("stat", d.name, err)
	}

	return described{FileInfo: info, name: path.Base(d.name)}, nil
}

func (d *directory) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.closed.Swap(true) {
		return failed("close", d.name, fs.ErrClosed)
	}

	d.left = nil

	return nil
}

// Sync fails as unsupported: the protocol syncs a file by its handle, and a directory has none to write through.
func (d *directory) Sync() error {
	if err := d.usable("sync"); err != nil {
		return err
	}

	return failed("sync", d.name, errors.ErrUnsupported)
}

func (d *directory) Read([]byte) (int, error) {
	return 0, d.refuse("read")
}

func (d *directory) ReadAt([]byte, int64) (int, error) {
	return 0, d.refuse("read")
}

func (d *directory) Write([]byte) (int, error) {
	return 0, d.refuse("write")
}

func (d *directory) WriteAt([]byte, int64) (int, error) {
	return 0, d.refuse("write")
}

func (d *directory) WriteString(string) (int, error) {
	return 0, d.refuse("write")
}

func (d *directory) Truncate(int64) error {
	return d.refuse("truncate")
}
