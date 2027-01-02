package filesystemtest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spf13/afero"

	"go.saifmahmud.name/pkg/filesystem"
)

const (
	// callWait is how long a call to the driver may take.
	callWait = 5 * time.Second

	// stepWait is how long a step of the suite may go on while every call it makes to the driver returns.
	stepWait = time.Minute

	// mostBytes and mostEntries are more than the suite ever reads of one open file or directory, and mostEmpty is how often
	// in a row one may give nothing without saying why, as often as bufio lets it. One that goes on past them never ends.
	mostBytes   = 16 << 20
	mostEntries = 100_000
	mostEmpty   = 100

	// mostVisits is more than any walk of the suite's visits.
	mostVisits = 2 * many
)

var (
	// errGivenUp is what a call to the driver fails with once its case has, so what's left of the case comes to an end.
	errGivenUp = errors.New("the suite has given up on the driver")

	// errEndless is what reading a file or a directory fails with when it goes on for longer than any the suite writes.
	errEndless = errors.New("the file never ends")
)

// watch knows which calls to a case's drivers are under way, so one that never returns can be told from a step that makes
// many.
type watch struct {
	mu      sync.Mutex
	started map[int]underWay
	last    int
	givenUp bool

	// long is whether a call may take as long as the step that makes it.
	long bool
}

// newWatch returns a watch over no calls yet.
func newWatch() *watch {
	return &watch{started: map[int]underWay{}}
}

// underWay is a call to a driver that hasn't returned.
type underWay struct {
	what  string
	since time.Time
}

// run makes call, a call to the driver, unless the suite has given up on it. A call that succeeds once it has returns
// errGivenUp too, so what it opened is there to be closed.
func (w *watch) run(what string, call func() error) error {
	if w.over() {
		return errGivenUp
	}

	givenUp, err := w.during(what, call)

	if err == nil && givenUp {
		return errGivenUp
	}

	return err
}

// over reports whether the suite has given up on the driver.
func (w *watch) over() bool {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.givenUp
}

// always makes call whether or not the suite has given up on the driver: one that releases something.
func (w *watch) always(what string, call func() error) error {
	_, err := w.during(what, call)

	return err
}

// during makes call, which is under way until it returns, and reports whether the suite has given up by then.
func (w *watch) during(what string, call func() error) (bool, error) {
	w.mu.Lock()
	w.last++
	n := w.last
	w.started[n] = underWay{what: what, since: time.Now()}
	w.mu.Unlock()

	err := call()

	w.mu.Lock()
	defer w.mu.Unlock()

	delete(w.started, n)

	return w.givenUp, err
}

// takesLong sets whether the calls from now on may each take as long as the step that makes them, and not callWait alone.
func (w *watch) takesLong(long bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.long = long
}

// stuck returns the name of a call that has been under way for longer than callWait, having given up on the driver for it,
// or "", as it does while a call may take long.
func (w *watch) stuck() string {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.long {
		return ""
	}

	for _, c := range w.started {
		if time.Since(c.since) > callWait {
			w.abandon()

			return c.what
		}
	}

	return ""
}

// giveUp gives up on the driver.
func (w *watch) giveUp() {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.abandon()
}

// abandon has every later call to the driver fail, but for those that release something, and forgets the ones under way,
// which aren't held against those. mu is held.
func (w *watch) abandon() {
	w.givenUp = true
	clear(w.started)
}

// watched is the driver under test, each call to which is watched. The suite keeps the filesystem it opened to make
// symbolic links with, which a disk can't.
type watched struct {
	filesystem.Driver

	w     *watch
	files afero.Fs
}

// Open opens the driver, and returns its filesystem, watched. One that opens once the suite has given up is closed then, as
// nobody else will.
func (d *watched) Open(ctx context.Context) (afero.Fs, error) {
	opened := false

	err := d.w.run("Open of the driver", func() error {
		files, err := d.Driver.Open(ctx)
		if err != nil {
			return err
		}

		d.files, opened = files, true

		return nil
	})
	if err != nil {
		if opened {
			err = errors.Join(err, d.Driver.Close(context.WithoutCancel(ctx)))
		}

		return nil, err
	}

	return &watchedFs{Fs: d.files, w: d.w}, nil
}

// Close closes the driver.
func (d *watched) Close(ctx context.Context) error {
	return d.w.always("Close of the driver", func() error { return d.Driver.Close(ctx) })
}

// watchedFs is a driver's filesystem, each call to which is watched.
type watchedFs struct {
	afero.Fs

	w *watch
}

// open returns the file open gives, watched. One that opens once the suite has given up is closed then, as nobody else will.
func (f *watchedFs) open(what string, open func() (afero.File, error)) (afero.File, error) {
	var file afero.File

	err := f.w.run(what, func() error {
		opened, err := open()
		if err != nil {
			return err
		}

		file = opened

		return nil
	})
	if err != nil {
		if file != nil {
			err = errors.Join(err, file.Close())
		}

		return nil, err
	}

	return &watchedFile{File: file, w: f.w}, nil
}

func (f *watchedFs) Create(name string) (afero.File, error) {
	return f.open("Create of "+name, func() (afero.File, error) { return f.Fs.Create(name) })
}

func (f *watchedFs) Open(name string) (afero.File, error) {
	return f.open("Open of "+name, func() (afero.File, error) { return f.Fs.Open(name) })
}

func (f *watchedFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	return f.open("OpenFile of "+name, func() (afero.File, error) { return f.Fs.OpenFile(name, flag, perm) })
}

func (f *watchedFs) Mkdir(name string, perm os.FileMode) error {
	return f.w.run("Mkdir of "+name, func() error { return f.Fs.Mkdir(name, perm) })
}

func (f *watchedFs) MkdirAll(name string, perm os.FileMode) error {
	return f.w.run("MkdirAll of "+name, func() error { return f.Fs.MkdirAll(name, perm) })
}

func (f *watchedFs) Remove(name string) error {
	return f.w.run("Remove of "+name, func() error { return f.Fs.Remove(name) })
}

func (f *watchedFs) RemoveAll(name string) error {
	return f.w.run("RemoveAll of "+name, func() error { return f.Fs.RemoveAll(name) })
}

func (f *watchedFs) Rename(oldname, newname string) error {
	return f.w.run("Rename of "+oldname, func() error { return f.Fs.Rename(oldname, newname) })
}

func (f *watchedFs) Stat(name string) (os.FileInfo, error) {
	var info os.FileInfo

	err := f.w.run("Stat of "+name, func() error {
		var err error

		info, err = f.Fs.Stat(name)

		return err
	})

	return info, err
}

// LstatIfPossible asks the driver's filesystem when it has a way to, and otherwise does what a disk does.
func (f *watchedFs) LstatIfPossible(name string) (os.FileInfo, bool, error) {
	lstater, ok := f.Fs.(afero.Lstater)

	if !ok {
		info, err := f.Stat(name)

		return info, false, err
	}

	var (
		info  os.FileInfo
		asked bool
	)

	err := f.w.run("LstatIfPossible of "+name, func() error {
		var err error

		info, asked, err = lstater.LstatIfPossible(name)

		return err
	})

	return info, asked, err
}

func (f *watchedFs) Chmod(name string, mode os.FileMode) error {
	return f.w.run("Chmod of "+name, func() error { return f.Fs.Chmod(name, mode) })
}

func (f *watchedFs) Chown(name string, uid, gid int) error {
	return f.w.run("Chown of "+name, func() error { return f.Fs.Chown(name, uid, gid) })
}

func (f *watchedFs) Chtimes(name string, atime, mtime time.Time) error {
	return f.w.run("Chtimes of "+name, func() error { return f.Fs.Chtimes(name, atime, mtime) })
}

// watchedFile is a driver's open file, each call to which is watched. It has each quicker way of copying and listing that
// afero and io look for: the driver's own when its file has one, and otherwise what's done for a file without.
type watchedFile struct {
	afero.File

	w *watch

	// closed is whether the file was closed: a second Close isn't the driver's to answer, since io.Closer leaves it open.
	closed atomic.Bool

	mu sync.Mutex

	// bytes and entries are what the file has given so far. mu guards them.
	bytes, entries given
}

// given is how much a file has given, and how often in a row it gave nothing and didn't say why.
type given struct{ total, empty int }

// more adds n to what the file has given, in a call that returned err, and returns err, or errEndless once that's more
// than most.
func (f *watchedFile) more(so *given, n int, err error, most int) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	so.total += n

	switch {
	case err != nil:
		return err
	case n > 0:
		so.empty = 0
	default:
		so.empty++
	}

	if so.total > most || so.empty > mostEmpty {
		return fmt.Errorf("%w: it gave %d, and then nothing %d times in a row", errEndless, so.total, so.empty)
	}

	return nil
}

// count returns what call does, a call that reads or writes some bytes.
func (f *watchedFile) count(what string, call func() (int, error)) (int, error) {
	var n int

	err := f.w.run(what+" of "+f.File.Name(), func() error {
		var err error

		n, err = call()

		return err
	})

	return n, err
}

// Close closes the driver's file the first time, and does nothing after that.
func (f *watchedFile) Close() error {
	if f.closed.Swap(true) {
		return nil
	}

	return f.w.always("Close of "+f.File.Name(), f.File.Close)
}

// Read fails once the file has given more than any the suite writes.
func (f *watchedFile) Read(b []byte) (int, error) {
	n, err := f.count("Read", func() (int, error) { return f.File.Read(b) })

	return n, f.more(&f.bytes, n, err, mostBytes)
}

// ReadAt fails as Read does.
func (f *watchedFile) ReadAt(b []byte, off int64) (int, error) {
	n, err := f.count("ReadAt", func() (int, error) { return f.File.ReadAt(b, off) })

	return n, f.more(&f.bytes, n, err, mostBytes)
}

func (f *watchedFile) Write(b []byte) (int, error) {
	return f.count("Write", func() (int, error) { return f.File.Write(b) })
}

func (f *watchedFile) WriteAt(b []byte, off int64) (int, error) {
	return f.count("WriteAt", func() (int, error) { return f.File.WriteAt(b, off) })
}

func (f *watchedFile) WriteString(s string) (int, error) {
	return f.count("WriteString", func() (int, error) { return f.File.WriteString(s) })
}

func (f *watchedFile) Seek(offset int64, whence int) (int64, error) {
	n, err := f.copied("Seek", func() (int64, error) { return f.File.Seek(offset, whence) })

	return n, err
}

// copied returns what call does, a call whose bytes are counted in an int64.
func (f *watchedFile) copied(what string, call func() (int64, error)) (int64, error) {
	var n int64

	err := f.w.run(what+" of "+f.File.Name(), func() error {
		var err error

		n, err = call()

		return err
	})

	return n, err
}

// limited is what the driver's own WriteTo writes to. It fails once the file has given more than any the suite writes, and
// once the suite has given up, so a copy that never ends doesn't go on for ever.
type limited struct {
	to io.Writer
	f  *watchedFile
}

func (l limited) Write(b []byte) (int, error) {
	if l.f.w.over() {
		return 0, errGivenUp
	}

	n, err := l.to.Write(b)

	return n, l.f.more(&l.f.bytes, n, err, mostBytes)
}

// WriteTo copies the file to w, as io.Copy does a file that has no WriteTo when the driver's hasn't.
func (f *watchedFile) WriteTo(w io.Writer) (int64, error) {
	if quick, ok := f.File.(io.WriterTo); ok {
		return f.copied("WriteTo", func() (int64, error) { return quick.WriteTo(limited{to: w, f: f}) })
	}

	return io.Copy(w, struct{ io.Reader }{f})
}

// ReadFrom copies r to the file, as io.Copy does to a file that has no ReadFrom when the driver's hasn't.
func (f *watchedFile) ReadFrom(r io.Reader) (int64, error) {
	if quick, ok := f.File.(io.ReaderFrom); ok {
		return f.copied("ReadFrom", func() (int64, error) { return quick.ReadFrom(r) })
	}

	return io.Copy(struct{ io.Writer }{f}, r)
}

func (f *watchedFile) Truncate(size int64) error {
	return f.w.run("Truncate of "+f.File.Name(), func() error { return f.File.Truncate(size) })
}

func (f *watchedFile) Sync() error {
	return f.w.run("Sync of "+f.File.Name(), f.File.Sync)
}

func (f *watchedFile) Stat() (os.FileInfo, error) {
	var info os.FileInfo

	err := f.w.run("Stat of the open "+f.File.Name(), func() error {
		var err error

		info, err = f.File.Stat()

		return err
	})

	return info, err
}

func (f *watchedFile) Readdir(n int) ([]os.FileInfo, error) {
	var infos []os.FileInfo

	err := f.w.run("Readdir of "+f.File.Name(), func() error {
		var err error

		infos, err = f.File.Readdir(n)

		return err
	})

	return infos, f.more(&f.entries, len(infos), err, mostEntries)
}

func (f *watchedFile) Readdirnames(n int) ([]string, error) {
	var names []string

	err := f.w.run("Readdirnames of "+f.File.Name(), func() error {
		var err error

		names, err = f.File.Readdirnames(n)

		return err
	})

	return names, f.more(&f.entries, len(names), err, mostEntries)
}

// ReadDir lists the directory as the driver's file does, or from what its Readdir gives when it has no ReadDir, which is
// what afero does then.
func (f *watchedFile) ReadDir(n int) ([]fs.DirEntry, error) {
	var entries []fs.DirEntry

	quick, ok := f.File.(fs.ReadDirFile)

	if !ok {
		infos, err := f.Readdir(n)

		for _, info := range infos {
			entries = append(entries, fs.FileInfoToDirEntry(info))
		}

		return entries, err
	}

	err := f.w.run("ReadDir of "+f.File.Name(), func() error {
		var err error

		entries, err = quick.ReadDir(n)

		return err
	})

	return entries, f.more(&f.entries, len(entries), err, mostEntries)
}
