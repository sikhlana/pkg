package filesystemtest_test

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/afero"

	"go.saifmahmud.name/pkg/filesystem"
)

// brokenDriver is a driver that breaks the contract in the way kind says, and what the suite makes of it.
type brokenDriver struct {
	kind   string
	driver func(t *testing.T) filesystem.Driver

	// fails are the cases it fails, and mayFail those it can too, and mentions is part of what the output says.
	fails    []string
	mayFail  []string
	mentions string

	// omits is what the output doesn't say, when it isn't "", and hangs whether a case has to wait for a call to fail.
	omits string
	hangs bool
}

// brokenDrivers returns a driver for each way of breaking the contract, at least one for each of the suite's cases.
func brokenDrivers() []brokenDriver {
	var drivers []brokenDriver

	drivers = append(drivers, brokenOpening()...)
	drivers = append(drivers, brokenReads()...)
	drivers = append(drivers, brokenWrites()...)
	drivers = append(drivers, brokenCuts()...)
	drivers = append(drivers, brokenNames()...)
	drivers = append(drivers, brokenChanges()...)
	drivers = append(drivers, brokenTrees()...)
	drivers = append(drivers, brokenRenames()...)

	return append(drivers, brokenListings()...)
}

// brokenOpening returns the drivers that open wrongly, or never come back.
func brokenOpening() []brokenDriver {
	return []brokenDriver{
		{
			kind:     "a context kept from opening",
			driver:   func(*testing.T) filesystem.Driver { return tied{filesystem.NewMemory()} },
			fails:    allCases(),
			mentions: "context canceled",
		},
		{
			kind: "a second opening that fails",
			driver: func(*testing.T) filesystem.Driver {
				return once{Driver: filesystem.NewMemory(), opened: new(atomic.Bool)}
			},
			fails:    []string{caseOpening},
			mentions: "opening the disk",
		},
		{
			kind: "a call that never returns",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					if name == "missing" {
						select {}
					}

					return files.OpenFile(name, flag, perm)
				}}
			}),
			fails:    []string{caseMissing},
			mentions: "the driver's Open of missing didn't return within 5s",
			hangs:    true,
		},
		{
			kind: "a wrong turn when calls overlap",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				var last atomic.Pointer[string]

				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					last.Store(&name)
					time.Sleep(time.Millisecond)

					return files.OpenFile(*last.Load(), flag, perm)
				}}
			}),
			fails:    []string{caseConcurrent},
			mayFail:  []string{caseUnderReader, caseExclusive, caseMany},
			mentions: "writing 100 files at once",
		},
		{
			kind: "a lock that's kept once the context has ended",
			driver: func(*testing.T) filesystem.Driver {
				return locking{Driver: filesystem.NewMemory(), held: new(atomic.Bool)}
			},
			fails:    []string{caseOpening},
			mentions: "opening the disk",
		},
		{
			kind:     "a call that never returns, over a disk that's slow to close",
			driver:   hangingAnd(func(bool) { time.Sleep(300 * time.Millisecond) }),
			fails:    []string{caseMissing},
			mentions: "the driver's Open of missing didn't return within 5s",
			omits:    "closing the disk",
			hangs:    true,
		},
		{
			kind: "a call that never returns, and a disk that doesn't close after it",
			driver: hangingAnd(func(hung bool) {
				if hung {
					select {}
				}
			}),
			fails:    []string{caseMissing},
			mentions: "closing the disk: the driver's Close of the driver didn't return within 5s",
			hangs:    true,
		},
	}
}

// brokenReads returns the drivers whose files read, end, or are found wrong.
func brokenReads() []brokenDriver { //nolint:gocognit // Each of them is a few lines.
	return []brokenDriver{
		{
			kind: "a seek to before the start",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, seek: func(offset int64, whence int) (int64, error) {
						if at, err := file.Seek(offset, whence); err == nil {
							return at, nil
						}

						return file.Seek(0, io.SeekStart)
					}}
				})
			}),
			fails:    []string{caseReads},
			mentions: "before the start",
		},
		{
			kind: "an end that never comes",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					if info, err := file.Stat(); err != nil || info.IsDir() {
						return file
					}

					return &fileCalls{File: file, read: func(b []byte) (int, error) {
						n, err := file.Read(b)

						if err == io.EOF { //nolint:errorlint // What's broken: it's never told.
							err = nil
						}

						return n, err
					}}
				})
			}),
			fails:    readingCases(),
			mentions: "the file never ends",
		},
		{
			kind: "an end that's wrapped",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, flag int) afero.File {
					if flag&os.O_WRONLY != 0 {
						return file
					}

					return &fileCalls{File: file, read: func(b []byte) (int, error) {
						n, err := file.Read(b)

						if err == io.EOF { //nolint:errorlint // What's broken: it's wrapped.
							err = fmt.Errorf("reading %s: %w", file.Name(), err)
						}

						return n, err
					}}
				})
			}),
			fails:    readingCases(),
			mentions: "EOF",
		},
		{
			kind: "a writer's failure taken for the end",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File { return quickCopy{file} })
			}),
			fails:    []string{caseFlags, caseIO, caseDirectory},
			mentions: "io.Copy to a writer that fails, from 0: its error is <nil> for the suite's writer failed",
		},
		{
			kind: "a reader's failure taken for its end",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File { return quickFill{file} })
			}),
			fails:    []string{caseWrites, caseIO, caseFailed, caseDirectory},
			mentions: "writing from a reader that fails was reported as done",
		},
		{
			kind: "a file named by its full path",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, name: "/srv/files/" + file.Name()}
				})
			}),
			fails:    []string{caseName},
			mentions: "/srv/files/a/b.txt",
		},
		{
			kind:     "an open file that's lost with its name",
			driver:   memoryWith(func(files afero.Fs) afero.Fs { return openedWith(files, reopening(files)) }),
			fails:    []string{caseOutlives},
			mayFail:  []string{caseUnderReader},
			mentions: "a file that was replaced while it's open",
		},
		{
			kind: "an end that never comes at an offset",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					if info, err := file.Stat(); err != nil || info.IsDir() {
						return file
					}

					return &fileCalls{File: file, readAt: func(b []byte, off int64) (int, error) {
						n, err := file.ReadAt(b, off)

						if err == io.EOF { //nolint:errorlint // What's broken: it's never told.
							err = nil
						}

						return n, err
					}}
				})
			}),
			fails:    []string{caseReads, caseIO, caseConcurrent},
			mentions: "the file never ends",
		},
		{
			kind: "a copy that never ends",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					if info, err := file.Stat(); err != nil || info.IsDir() {
						return file
					}

					return endlessCopy{file}
				})
			}),
			fails:    []string{caseFlags, caseCopies, caseIO, caseOutlives},
			mentions: "the file never ends",
		},
		{
			kind: "a read at an offset that moves the file",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					if info, err := file.Stat(); err != nil || info.IsDir() {
						return file
					}

					return &fileCalls{File: file, readAt: func(b []byte, off int64) (int, error) {
						if _, err := file.Seek(off, io.SeekStart); err != nil {
							return 0, err
						}

						n, err := io.ReadFull(file, b)

						if errors.Is(err, io.ErrUnexpectedEOF) {
							err = io.EOF
						}

						return n, err
					}}
				})
			}),
			fails:    []string{caseReads, caseIO},
			mentions: "a.txt",
		},
		{
			kind: "reads at offsets that take turns",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					if info, err := file.Stat(); err != nil || info.IsDir() {
						return file
					}

					return &fileCalls{File: file, readAt: func(b []byte, off int64) (int, error) {
						return inTurn(file, off, func() (int, error) {
							n, err := io.ReadFull(file, b)

							if errors.Is(err, io.ErrUnexpectedEOF) {
								err = io.EOF
							}

							return n, err
						})
					}}
				})
			}),
			fails:    []string{caseReads},
			mentions: "reading one open file at many offsets at once",
		},
		{
			kind: "a file opened to write that reads as an empty one",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, flag int) afero.File {
					if flag&os.O_WRONLY == 0 {
						return file
					}

					return &fileCalls{File: file, read: func([]byte) (int, error) { return 0, io.EOF }}
				})
			}),
			fails:    []string{caseFlags},
			mentions: "opening a file that's there with O_WRONLY",
		},
		{
			kind: "a quicker copy of a file that's written too that has nothing",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, flag int) afero.File {
					if flag&os.O_RDWR == 0 {
						return file
					}

					return emptyCopy{file}
				})
			}),
			fails:    []string{caseFlags},
			mentions: "copying it, opening",
		},
		{
			kind: "a read before the start taken for one from it",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{
						File:   file,
						readAt: func(b []byte, off int64) (int, error) { return file.ReadAt(b, max(off, 0)) },
					}
				})
			}),
			fails:    []string{caseReads},
			mentions: "reading at an offset before the start was reported as done",
		},
		{
			kind: "a large read at an offset that stops short",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, readAt: func(b []byte, off int64) (int, error) {
						return file.ReadAt(b[:min(len(b), 64<<10)], off)
					}}
				})
			}),
			fails:    []string{caseReads},
			mentions: "65536 bytes reported for 1048579, and no error",
		},
	}
}

// brokenWrites returns the drivers whose files are written wrong.
func brokenWrites() []brokenDriver { //nolint:gocognit // Each of them is a few lines.
	return []brokenDriver{
		{
			kind: "a file that's emptied by opening it",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					if flag&os.O_CREATE != 0 && flag&(os.O_APPEND|os.O_EXCL) == 0 {
						flag |= os.O_TRUNC
					}

					return files.OpenFile(name, flag, perm)
				}}
			}),
			fails:    []string{caseFlags},
			mentions: "opening a file that's there with O_WRONLY|O_CREATE",
		},
		{
			kind: "a write to a file opened to read that's dropped",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, flag int) afero.File {
					if flag&(os.O_WRONLY|os.O_RDWR) != 0 {
						return file
					}

					return &fileCalls{File: file, write: func(b []byte) (int, error) { return len(b), nil }}
				})
			}),
			fails:    []string{caseWrites, caseDirectory},
			mentions: "to a file opened to read with Open was reported as done",
		},
		{
			kind: "a write at an offset that's dropped when appending",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, flag int) afero.File {
					if flag&os.O_APPEND == 0 {
						return file
					}

					return &fileCalls{File: file, writeAt: func(b []byte, _ int64) (int, error) { return len(b), nil }}
				})
			}),
			fails:    []string{caseAppends},
			mentions: "six,seven",
		},
		{
			kind: "a file that isn't emptied",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					return files.OpenFile(name, flag&^os.O_TRUNC, perm)
				}}
			}),
			fails:    []string{caseFlags, caseWrites, caseTruncates, caseCopies},
			mentions: "a.txt",
		},
		{
			kind: "a write at an offset that does nothing",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, flag int) afero.File {
					if flag&os.O_RDWR == 0 {
						return file
					}

					return &fileCalls{File: file, writeAt: func([]byte, int64) (int, error) { return 0, nil }}
				})
			}),
			fails:    []string{caseOffsets, caseIO},
			mentions: "0 bytes reported for 3, and no error",
		},
		{
			kind: "a sync that fails",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, sync: func() error { return errBroken }}
				})
			}),
			fails:    []string{caseSyncs},
			mentions: "syncing",
		},
		{
			kind: "an appended part that overwrites",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					file, err := files.OpenFile(name, flag&^os.O_APPEND, perm)

					if err != nil || flag&os.O_APPEND == 0 {
						return file, err
					}

					_, err = file.Seek(0, io.SeekEnd)

					return file, err
				}}
			}),
			fails:    []string{caseFlags, caseAppends},
			mentions: "first,zero,",
		},
		{
			kind: "an append that's ignored where it reads too",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					if flag&os.O_RDWR != 0 {
						flag &^= os.O_APPEND
					}

					return files.OpenFile(name, flag, perm)
				}}
			}),
			fails:    []string{caseFlags},
			mentions: "opening a file that's there with O_RDWR|O_APPEND",
		},
		{
			kind: "a file that's emptied only where it may be created",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					if flag&os.O_CREATE == 0 {
						flag &^= os.O_TRUNC
					}

					return files.OpenFile(name, flag, perm)
				}}
			}),
			fails:    []string{caseFlags},
			mentions: "opening a file that's there with O_WRONLY|O_TRUNC",
		},
		{
			kind: "a copy to a file opened to read that's dropped",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, flag int) afero.File {
					if flag&(os.O_WRONLY|os.O_RDWR) != 0 {
						return file
					}

					return quickDrop{file}
				})
			}),
			fails:    []string{caseWrites, caseDirectory},
			mentions: "copying to a file opened to read with Open was reported as done",
		},
		{
			kind: "an end that's where it was on opening",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					info, err := file.Stat()
					if err != nil {
						return file
					}

					size := info.Size()

					return &fileCalls{File: file, seek: func(offset int64, whence int) (int64, error) {
						if whence == io.SeekEnd {
							offset, whence = size+offset, io.SeekStart
						}

						return file.Seek(offset, whence)
					}}
				})
			}),
			fails:    []string{caseWrites},
			mentions: "it says 0, and it's at 17",
		},
		{
			kind: "a large write that's cut",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, write: func(b []byte) (int, error) {
						if _, err := file.Write(b[:min(len(b), 64<<10)]); err != nil {
							return 0, err
						}

						return len(b), nil
					}}
				})
			}),
			fails:    []string{caseWrites, caseIO},
			mentions: "large has other bytes",
		},
		{
			kind: "a part past the end that goes to the end",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, write: func(b []byte) (int, error) {
						at, err := file.Seek(0, io.SeekCurrent)
						if err != nil {
							return 0, err
						}

						if end, endErr := file.Seek(0, io.SeekEnd); endErr != nil || at > end {
							return file.Write(b)
						}

						if _, err = file.Seek(at, io.SeekStart); err != nil {
							return 0, err
						}

						return file.Write(b)
					}}
				})
			}),
			fails:    []string{caseWrites},
			mentions: "shortend",
		},
		{
			kind: "an offset before the start taken for the start",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{
						File:    file,
						writeAt: func(b []byte, off int64) (int, error) { return file.WriteAt(b, max(off, 0)) },
					}
				})
			}),
			fails:    []string{caseOffsets},
			mentions: "writing at an offset before the start was reported as done",
		},
		{
			kind: "writes at offsets that take turns",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, flag int) afero.File {
					if flag&os.O_RDWR == 0 {
						return file
					}

					return &fileCalls{File: file, writeAt: func(b []byte, off int64) (int, error) {
						return inTurn(file, off, func() (int, error) { return file.Write(b) })
					}}
				})
			}),
			fails:    []string{caseOffsets},
			mentions: "parts has other bytes",
		},
		{
			kind: "a write at an offset that's kept only where the file is read too",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, flag int) afero.File {
					if flag&os.O_WRONLY == 0 || flag&os.O_APPEND != 0 {
						return file
					}

					return &fileCalls{File: file, writeAt: func(b []byte, _ int64) (int, error) { return len(b), nil }}
				})
			}),
			fails:    []string{caseOffsets},
			mentions: "0123abc789",
		},
		{
			kind: "a quicker copy to a file that starts it over",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File { return startOver{file} })
			}),
			fails:    []string{caseCopies},
			mentions: "head alpha beta",
		},
		{
			// As an upload that starts with the first write, or ends with the file's closing, does.
			kind: "a file that's emptied once something is written",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					file, err := files.OpenFile(name, flag&^os.O_TRUNC, perm)

					if err != nil || flag&os.O_TRUNC == 0 {
						return file, err
					}

					return &fileCalls{File: file, before: sync.OnceFunc(func() { _ = file.Truncate(0) })}, nil
				}}
			}),
			fails:    []string{caseFlags},
			mentions: "and closing it",
		},
	}
}

// brokenCuts returns the drivers whose files are cut short or extended wrong.
func brokenCuts() []brokenDriver { //nolint:gocognit // Each of them is a few lines.
	return []brokenDriver{
		{
			kind: "a truncation that does nothing",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, truncate: func(int64) error { return nil }}
				})
			}),
			fails:    []string{caseTruncates, caseDirectory},
			mentions: "cutting a directory short was reported as done",
		},
		{
			kind: "a truncation that moves the file",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, truncate: func(size int64) error {
						if err := file.Truncate(size); err != nil {
							return err
						}

						return second(file.Seek(0, io.SeekEnd))
					}}
				})
			}),
			fails:    []string{caseTruncates},
			mentions: "0123XY",
		},
		{
			kind: "a truncation to nothing that's ignored",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					if info, err := file.Stat(); err != nil || info.IsDir() {
						return file
					}

					return &fileCalls{File: file, truncate: func(size int64) error {
						if size == 0 {
							return nil
						}

						return file.Truncate(size)
					}}
				})
			}),
			fails:    []string{caseTruncates},
			mentions: "XY2345",
		},
		{
			kind: "what was cut that comes back",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					was := ""

					return &fileCalls{File: file, truncate: func(size int64) error {
						held, err := afero.ReadFile(files, file.Name())
						if err != nil {
							return err
						}

						if err = file.Truncate(size); err != nil || int64(len(was)) < size || size <= int64(len(held)) {
							was = string(held)

							return err
						}

						return second(file.WriteAt([]byte(was[:size]), 0))
					}}
				})
			}),
			fails:    []string{caseTruncates},
			mentions: "012345",
		},
		{
			kind: "a file that's cut only where it's read too",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, flag int) afero.File {
					if flag&os.O_WRONLY == 0 {
						return file
					}

					return &fileCalls{File: file, truncate: func(int64) error { return nil }}
				})
			}),
			fails:    []string{caseTruncates},
			mentions: "01XY45",
		},
		{
			kind: "a cut to less than nothing that's ignored",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, truncate: func(size int64) error {
						if size < 0 {
							return nil
						}

						return file.Truncate(size)
					}}
				})
			}),
			fails:    []string{caseTruncates},
			mentions: "cutting a file to less than nothing was reported as done",
		},
	}
}

// reopening returns what has a file that's read open its name again for each read.
func reopening(files afero.Fs) func(file afero.File, flag int) afero.File {
	return func(file afero.File, flag int) afero.File {
		if info, err := file.Stat(); err != nil || info.IsDir() || flag != os.O_RDONLY {
			return file
		}

		return &fileCalls{File: file, read: func(b []byte) (int, error) {
			at, err := file.Seek(0, io.SeekCurrent)
			if err != nil {
				return 0, err
			}

			again, err := files.Open(file.Name())
			if err != nil {
				return 0, err
			}
			defer again.Close()

			n, err := again.ReadAt(b, at)

			if n > 0 {
				err = nil
			}

			if _, seekErr := file.Seek(int64(n), io.SeekCurrent); seekErr != nil {
				return n, seekErr
			}

			return n, err
		}}
	}
}

// brokenNames returns the drivers that take a name for another, or something missing for something there.
func brokenNames() []brokenDriver { //nolint:gocognit // Each of them is a few lines.
	return []brokenDriver{
		{
			kind: "a name that's decoded",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					return files.OpenFile(strings.ReplaceAll(name, "%41", "A"), flag, perm)
				}}
			}),
			fails:    []string{caseNames},
			mentions: "a listing gives each name back as it was",
		},
		{
			kind: "a removal of what's missing that succeeds",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, remove: func(name string) error {
					if !isThere(files, name) {
						return nil
					}

					return files.Remove(name)
				}}
			}),
			fails:    []string{caseMissing},
			mentions: "was reported as done",
		},
		{
			kind: "an error of its own for what's under a file",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, stat: func(name string) (os.FileInfo, error) {
					if parent, err := files.Stat(path.Dir(name)); err == nil && !parent.IsDir() {
						return nil, errBroken
					}

					return files.Stat(name)
				}}
			}),
			fails:    []string{caseMissing},
			mentions: "describing a.txt/under",
		},
		{
			kind: "a missing parent created",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					if flag&os.O_CREATE != 0 {
						if err := files.MkdirAll(path.Dir(name), 0o755); err != nil {
							return nil, err
						}
					}

					return files.OpenFile(name, flag, perm)
				}}
			}),
			fails:    []string{caseParent},
			mentions: "a temporary file in a missing parent was reported as done",
		},
		{
			kind: "a file there already in a parent's place",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, mkdirAll: func(name string, perm os.FileMode) error {
					if err := files.MkdirAll(name, perm); err != nil {
						return &fs.PathError{Op: "mkdir", Path: name, Err: fs.ErrExist}
					}

					return nil
				}}
			}),
			fails:    []string{caseUnderFile},
			mentions: "file already exists",
		},
		{
			kind: "an exclusive create that isn't",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					return files.OpenFile(name, flag&^os.O_EXCL, perm)
				}}
			}),
			fails:    []string{caseFlags, caseExclusive, caseFailed},
			mentions: "creating a file over a directory",
		},
		{
			// As afero's own memory filesystem does.
			kind: "an exclusive create with a gap",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					if flag&os.O_EXCL != 0 && isThere(files, name) {
						return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrExist}
					}

					runtime.Gosched() // As while a server answers.

					return files.OpenFile(name, flag&^os.O_EXCL, perm)
				}}
			}),
			fails:    []string{caseExclusive},
			mentions: "callers were first at one name",
		},
		{
			kind: "making a directory with a gap",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, mkdir: func(name string, perm os.FileMode) error {
					if isThere(files, name) || !isThere(files, path.Dir(name)) {
						return files.Mkdir(name, perm)
					}

					runtime.Gosched() // As while a server answers.

					return files.MkdirAll(name, perm)
				}}
			}),
			fails:    []string{caseExclusive},
			mentions: "map[making a directory:",
		},
		{
			kind: "a name that's made UTF-8",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					return files.OpenFile(strings.ToValidUTF8(name, "?"), flag, perm)
				}}
			}),
			fails:    []string{caseNames},
			mentions: "a listing gives back a name that isn't UTF-8",
		},
		{
			kind: "a name that loses its spaces",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					return files.OpenFile(strings.TrimSpace(name), flag, perm)
				}}
			}),
			fails:    []string{caseNames},
			mentions: "a listing gives each name back as it was",
		},
		{
			kind: "a rename to under a file that says something is there",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, rename: func(oldname, newname string) error {
					info, err := files.Stat(path.Dir(newname))

					if err != nil || info.IsDir() || !isThere(files, oldname) {
						return files.Rename(oldname, newname)
					}

					return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: fs.ErrExist}
				}}
			}),
			fails:    []string{caseUnderFile},
			mentions: "renaming a file to under another",
		},
		{
			kind: "a file that's listed as an empty directory",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					if info, err := file.Stat(); err != nil || info.IsDir() {
						return file
					}

					return &fileCalls{File: file, readdir: func(int) ([]os.FileInfo, error) { return nil, io.EOF }}
				})
			}),
			fails:    []string{caseUnderFile},
			mentions: "listing a file with",
		},
	}
}

// brokenChanges returns the drivers that say they changed something and didn't.
func brokenChanges() []brokenDriver { //nolint:gocognit // Each of them is a few lines.
	return []brokenDriver{
		{
			kind: "a directory whose mode doesn't say so",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, stat: func(name string) (os.FileInfo, error) {
					info, err := files.Stat(name)
					if err != nil {
						return nil, err
					}

					return flatInfo{info}, nil
				}}
			}),
			fails:    []string{casePermissions, caseMode, caseKnown},
			mentions: "besides its permissions",
		},
		{
			// As afero's own SFTP driver does.
			kind: "a mode set by opening a file",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					file, err := files.OpenFile(name, flag, perm)

					if err != nil || name == "." {
						return file, err
					}

					return file, files.Chmod(name, perm|0o600)
				}}
			}),
			fails:    []string{casePermissions},
			mentions: "opening a file that's there leaves its mode",
		},
		{
			kind: "a mode that isn't changed",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, chmod: func(name string, _ os.FileMode) error {
					_, err := files.Stat(name)

					return err
				}}
			}),
			fails:    []string{caseMode},
			mentions: "the mode the file was given",
		},
		{
			kind: "a mode without its special bits",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, chmod: func(name string, mode os.FileMode) error {
					return files.Chmod(name, mode.Perm())
				}}
			}),
			fails:    []string{caseMode},
			mentions: "the mode the directory was given",
		},
		{
			kind: "a time that isn't changed",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, chtimes: func(name string, _, _ time.Time) error {
					_, err := files.Stat(name)

					return err
				}}
			}),
			fails:    []string{caseTimes},
			mentions: "when the file was modified",
		},
		{
			kind: "an owner that isn't changed",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, chown: func(name string, _, _ int) error {
					_, err := files.Stat(name)

					return err
				}}
			}),
			fails:    []string{caseOwners},
			mentions: "the owners a.txt was given",
		},
		{
			kind: "something unsupported that every storage has",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, seek: func(int64, int) (int64, error) {
						return 0, errors.ErrUnsupported
					}}
				})
			}),
			fails: []string{
				caseReads,
				caseFlags,
				caseWrites,
				caseTruncates,
				caseCopies,
				caseIO,
				caseAppends,
				caseConcurrent,
			},
			mentions: "unsupported operation",
		},
		{
			kind: "a mode set by making a directory that's there",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, mkdirAll: func(name string, perm os.FileMode) error {
					if err := files.MkdirAll(name, perm); err != nil {
						return err
					}

					return files.Chmod(name, perm)
				}}
			}),
			fails:    []string{casePermissions},
			mentions: "making a directory that's there leaves its mode",
		},
		{
			kind: "a mode that's set by emptying a file",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
					file, err := files.OpenFile(name, flag, perm)

					if err != nil || flag&os.O_TRUNC == 0 {
						return file, err
					}

					return file, files.Chmod(name, perm)
				}}
			}),
			fails:    []string{casePermissions},
			mentions: "opening a file that's there leaves its mode",
		},
		{
			kind: "a directory's mode that isn't changed",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, chmod: func(name string, mode os.FileMode) error {
					if info, err := files.Stat(name); err != nil || info.IsDir() {
						return err
					}

					return files.Chmod(name, mode)
				}}
			}),
			fails:    []string{caseMode},
			mentions: "the mode the directory was given",
		},
		{
			kind: "a mode that's refused for saying what it's of",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, chmod: func(name string, mode os.FileMode) error {
					if mode.Type() != 0 {
						return &fs.PathError{Op: "chmod", Path: name, Err: fs.ErrInvalid}
					}

					return files.Chmod(name, mode)
				}}
			}),
			fails:    []string{caseMode},
			mentions: "changing a directory's mode",
		},
		{
			kind: "the time a file was read taken for when it changed",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{
					Fs:      files,
					chtimes: func(name string, atime, _ time.Time) error { return files.Chtimes(name, atime, atime) },
				}
			}),
			fails:    []string{caseTimes},
			mentions: "when the file was modified",
		},
		{
			kind: "a directory's times that aren't changed",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, chtimes: func(name string, atime, mtime time.Time) error {
					if info, err := files.Stat(name); err != nil || info.IsDir() {
						return err
					}

					return files.Chtimes(name, atime, mtime)
				}}
			}),
			fails:    []string{caseTimes},
			mentions: "when the directory was modified",
		},
		{
			kind: "a directory's owners that aren't changed",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, chown: func(name string, uid, gid int) error {
					if info, err := files.Stat(name); err != nil || info.IsDir() {
						return err
					}

					return files.Chown(name, uid, gid)
				}}
			}),
			fails:    []string{caseOwners},
			mentions: "the owners dir was given",
		},
	}
}

// brokenTrees returns the drivers that lose what's in a directory, or keep what they shouldn't.
func brokenTrees() []brokenDriver { //nolint:gocognit // Each of them is a few lines.
	return []brokenDriver{
		{
			kind: "a directory read as an empty file",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					if info, err := file.Stat(); err != nil || !info.IsDir() {
						return file
					}

					return &fileCalls{File: file, read: func([]byte) (int, error) { return 0, io.EOF }}
				})
			}),
			fails:    []string{caseDirectory},
			mentions: "a directory was reported as done",
		},
		{
			kind: "a directory removed with what it holds",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, remove: func(name string) error {
					if _, err := files.Stat(name); err != nil {
						return err
					}

					return files.RemoveAll(name)
				}}
			}),
			fails:    []string{caseDirectory},
			mentions: "removing a directory that isn't empty was reported as done",
		},
		{
			kind: "a tree that isn't removed",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, removeAll: func(string) error { return nil }}
			}),
			fails:    []string{caseRemoved, caseMany},
			mentions: "tmp/a/b/c.txt",
		},
		{
			kind: "a missing tree that can't be removed",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, removeAll: func(name string) error {
					if _, err := files.Stat(name); err != nil {
						return err
					}

					return files.RemoveAll(name)
				}}
			}),
			fails:    []string{caseAgain},
			mentions: "removing everything under never",
		},
		{
			kind: "a full directory that's reported as missing",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, remove: func(name string) error {
					if err := files.Remove(name); err != nil {
						return &fs.PathError{Op: "remove", Path: name, Err: fs.ErrNotExist}
					}

					return nil
				}}
			}),
			fails:    []string{caseDirectory},
			mentions: "removing a directory that isn't empty",
		},
		{
			kind: "a write to a directory that's dropped",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					if info, err := file.Stat(); err != nil || !info.IsDir() {
						return file
					}

					return &fileCalls{File: file, write: func(b []byte) (int, error) { return len(b), nil }}
				})
			}),
			fails:    []string{caseDirectory},
			mentions: "to a directory was reported as done",
		},
		{
			kind: "a tree of which a thousand are removed",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, removeAll: func(name string) error {
					dir, err := files.Open(name)
					if err != nil {
						return files.RemoveAll(name)
					}
					defer dir.Close()

					held, err := dir.Readdirnames(1001)

					if err != nil || len(held) <= 1000 {
						return files.RemoveAll(name)
					}

					for _, under := range held[:1000] {
						if err = files.RemoveAll(path.Join(name, under)); err != nil {
							return err
						}
					}

					return nil
				}}
			}),
			fails:    []string{caseMany},
			mentions: "how much removing a tree of 1100 files left",
		},
		{
			kind: "a directory that fails to be made when another is first",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, mkdirAll: func(name string, perm os.FileMode) error {
					for i := range len(name) + 1 {
						if i < len(name) && name[i] != '/' || isThere(files, name[:i]) {
							continue
						}

						runtime.Gosched() // As while a server answers.

						if err := files.Mkdir(name[:i], perm); err != nil {
							return err
						}
					}

					return files.MkdirAll(name, perm) // It does nothing but fail over a file.
				}}
			}),
			fails:    []string{caseConcurrent},
			mentions: "nobody fails because another made a directory first",
		},
		{
			// As an SQL LIKE does when a name isn't escaped.
			kind: "a tree that's removed with those its name matches",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, removeAll: func(name string) error {
					infos, err := afero.ReadDir(files, path.Dir(name))
					if err != nil {
						return files.RemoveAll(name)
					}

					for _, info := range infos {
						if matched, _ := path.Match(
							strings.ReplaceAll(path.Base(name), "_", "?"),
							info.Name(),
						); matched {
							if err = files.RemoveAll(path.Join(path.Dir(name), info.Name())); err != nil {
								return err
							}
						}
					}

					return files.RemoveAll(name)
				}}
			}),
			fails:    []string{caseRemoved},
			mentions: "removing t_p, which would match tmp",
		},
	}
}

// brokenRenames returns the drivers that lose something when a file or a directory is renamed, or keep it from being.
func brokenRenames() []brokenDriver { //nolint:gocognit // Each of them is a few lines.
	return []brokenDriver{
		{
			kind: "a rename that copies",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, rename: func(oldname, newname string) error {
					held, err := afero.ReadFile(files, oldname)
					if err != nil {
						return files.Rename(oldname, newname)
					}

					if err = files.Rename(oldname, newname); err != nil || oldname == newname {
						return err
					}

					return afero.WriteFile(files, oldname, held, 0o644)
				}}
			}),
			fails:    []string{caseMoves, caseReplaces},
			mentions: "a.txt",
		},
		{
			kind: "a rename that won't replace",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, rename: func(oldname, newname string) error {
					if _, err := files.Stat(oldname); err != nil {
						return err
					}

					if _, err := files.Stat(newname); err == nil {
						return &fs.PathError{Op: "rename", Path: newname, Err: fs.ErrExist}
					}

					return files.Rename(oldname, newname)
				}}
			}),
			fails:    []string{caseReplaces, caseUnderReader, caseOutlives},
			mentions: "replacing a file by renaming",
		},
		{
			kind: "a rename with a gap",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, rename: func(oldname, newname string) error {
					if info, err := files.Stat(newname); err == nil && !info.IsDir() && oldname != newname {
						if old, oldErr := files.Stat(oldname); oldErr != nil || old.IsDir() {
							return files.Rename(oldname, newname)
						}

						if err = files.Remove(newname); err != nil {
							return err
						}
					}

					return files.Rename(oldname, newname)
				}}
			}),
			fails:    []string{caseUnderReader},
			mentions: "looking at a file while it's replaced",
		},
		{
			kind: "a directory that's replaced",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, rename: func(oldname, newname string) error {
					old, err := files.Stat(oldname)
					if err != nil {
						return err
					}

					if info, statErr := files.Stat(newname); statErr == nil && info.IsDir() && !old.IsDir() {
						if err = files.RemoveAll(newname); err != nil {
							return err
						}
					}

					return files.Rename(oldname, newname)
				}}
			}),
			fails:    []string{caseRefuses},
			mentions: "renaming a file over",
		},
		{
			kind: "a directory renamed without what it holds",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, rename: func(oldname, newname string) error {
					if err := files.Rename(oldname, newname); err != nil {
						return err
					}

					if info, err := files.Stat(newname); err != nil || !info.IsDir() {
						return err
					}

					return errors.Join(files.RemoveAll(newname), files.Mkdir(newname, 0o755))
				}}
			}),
			fails:    []string{caseRemoved, caseMany, caseMovesTree},
			mentions: "into/new/a.txt",
		},
		{
			kind: "a file that's lost when it's renamed to its own name",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, rename: func(oldname, newname string) error {
					if oldname != newname || !isThere(files, oldname) {
						return files.Rename(oldname, newname)
					}

					return files.RemoveAll(oldname)
				}}
			}),
			fails:    []string{caseMoves},
			mentions: "renaming b.txt to its own name lost something",
		},
		{
			kind: "a rename that loses the mode",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, rename: func(oldname, newname string) error {
					if err := files.Rename(oldname, newname); err != nil {
						return err
					}

					return files.Chmod(newname, 0o644)
				}}
			}),
			fails:    []string{caseMoves, caseReplaces, caseMovesTree},
			mentions: "a file keeps its mode when it's renamed",
		},
		{
			kind: "a renamed directory that loses what's past a thousand",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, rename: func(oldname, newname string) error {
					infos, err := afero.ReadDir(files, oldname)

					if err == nil && len(infos) > 1000 {
						for _, info := range infos[1000:] {
							if err = files.Remove(path.Join(oldname, info.Name())); err != nil {
								return err
							}
						}
					}

					return files.Rename(oldname, newname)
				}}
			}),
			fails:    []string{caseMany},
			mentions: "a renamed directory of 1100 files",
		},
		{
			kind: "a renamed directory whose files get new modes",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, rename: func(oldname, newname string) error {
					if err := files.Rename(oldname, newname); err != nil {
						return err
					}

					return afero.Walk(files, newname, func(name string, info os.FileInfo, err error) error {
						if err != nil || name == newname {
							return err
						}

						return files.Chmod(name, info.Mode()|0o044)
					})
				}}
			}),
			fails:    []string{caseMovesTree},
			mentions: "the modes in a directory that was renamed",
		},
	}
}

// brokenListings returns the drivers whose listings, or whose word about a file, are wrong.
func brokenListings() []brokenDriver { //nolint:gocognit // Each of them is a few lines.
	return []brokenDriver{
		{
			kind: "a listing that never ends",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, readdir: func(n int) ([]os.FileInfo, error) {
						again, err := files.Open(file.Name())
						if err != nil {
							return nil, err
						}
						defer again.Close()

						return again.Readdir(n)
					}}
				})
			}),
			fails:    []string{caseListings, caseMany},
			mentions: "a listing gives more than there is, and may never end",
		},
		{
			kind: "a listing that's given whole for a part",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, readdir: func(n int) ([]os.FileInfo, error) {
						infos, err := file.Readdir(-1)

						if n > 0 && err == nil && len(infos) == 0 {
							err = io.EOF
						}

						return infos, err
					}}
				})
			}),
			fails:    []string{caseListings, caseMany},
			mentions: "a part of a listing has more than was asked for",
		},
		{
			kind: "last entries that come with the end",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, readdir: func(n int) ([]os.FileInfo, error) {
						infos, err := file.Readdir(n)

						if err == nil && len(infos) < n {
							err = io.EOF
						}

						return infos, err
					}}
				})
			}),
			fails:    []string{caseListings, caseMany},
			mentions: "a listing's last entries come with io.EOF",
		},
		{
			kind: "names listed with their directory",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, names: func(n int) ([]string, error) {
						names, err := file.Readdirnames(n)

						for i, name := range names {
							names[i] = "./" + name
						}

						return names, err
					}}
				})
			}),
			fails:    []string{caseListings, casePatterns, caseMany},
			mentions: "*/01/a.csv",
		},
		{
			kind: "information that follows the file",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, stat: func(name string) (os.FileInfo, error) {
					info, err := files.Stat(name)
					if err != nil {
						return nil, err
					}

					return liveInfo{FileInfo: info, files: files, name: name}, nil
				}}
			}),
			fails:    []string{caseKnown},
			mentions: "kept from before the file changed",
		},
		{
			kind: "information that follows the file, from a listing alone",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, readdir: func(n int) ([]os.FileInfo, error) {
						infos, err := file.Readdir(n)

						for i, info := range infos {
							infos[i] = liveInfo{FileInfo: info, files: files, name: path.Join(file.Name(), info.Name())}
						}

						return infos, err
					}}
				})
			}),
			fails:    []string{caseKnown},
			mentions: "what listing its directory said, kept from before the file changed",
		},
		{
			kind: "a file left out of a listing of names",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, names: func(n int) ([]string, error) {
						names, err := file.Readdirnames(n)

						for i, name := range names {
							if name == "3.txt" || name == "b.csv" {
								return append(names[:i], names[i+1:]...), err
							}
						}

						return names, err
					}}
				})
			}),
			fails:    []string{caseWalks, casePatterns},
			mentions: "both ways of walking visit the same",
		},
		{
			kind: "links that are followed",
			driver: func(t *testing.T) filesystem.Driver {
				t.Helper()

				return altered{Driver: newLocal(t), change: func(files afero.Fs) afero.Fs {
					linker, _ := files.(afero.Linker)

					return followed{Fs: files, Linker: linker}
				}}
			},
			fails:    []string{caseLinks},
			mentions: "dir/again",
		},
		{
			kind: "entries that are given whole for a part",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					if info, err := file.Stat(); err != nil || !info.IsDir() {
						return file
					}

					return wholeEntries{file}
				})
			}),
			fails:    []string{caseListings},
			mentions: "a listing's last entries come with io.EOF",
		},
		{
			kind: "a listing that takes no number for none",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					if info, err := file.Stat(); err != nil || !info.IsDir() {
						return file
					}

					return &fileCalls{File: file, readdir: func(n int) ([]os.FileInfo, error) {
						if n == 0 {
							return nil, nil
						}

						return file.Readdir(n)
					}}
				})
			}),
			fails:    []string{caseListings},
			mentions: "ReadDir(0)",
		},
		{
			kind: "a listing that stops at a thousand",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, readdir: func(n int) ([]os.FileInfo, error) {
						if n > 0 {
							return file.Readdir(n)
						}

						infos, err := file.Readdir(1000)

						if err == io.EOF { //nolint:errorlint // As above, the end as itself.
							err = nil
						}

						return infos, err
					}}
				})
			}),
			fails:    []string{caseMany},
			mentions: "a listing of 1100 files",
		},
		{
			kind: "a listing that says another mode",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, readdir: func(n int) ([]os.FileInfo, error) {
						infos, err := file.Readdir(n)

						for i, info := range infos {
							if !info.IsDir() {
								infos[i] = withMode{FileInfo: info, mode: 0o111}
							}
						}

						return infos, err
					}}
				})
			}),
			fails:    []string{caseKnown},
			mentions: "what Stat says of a.txt, and a listing",
		},
		{
			kind: "a mode that follows the file",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return &calls{Fs: files, stat: func(name string) (os.FileInfo, error) {
					info, err := files.Stat(name)
					if err != nil {
						return nil, err
					}

					return liveMode{liveInfo{FileInfo: info, files: files, name: name}}, nil
				}}
			}),
			fails:    []string{caseKnown},
			mentions: "kept from before the file changed",
		},
		{
			kind: "a link to a full directory that's taken for it",
			driver: onLocal(func(files afero.Fs) afero.Fs {
				linker, _ := files.(afero.Linker)
				lstater, _ := files.(afero.Lstater)

				return linked{Fs: files, Linker: linker, Lstater: lstater, remove: func(name string) error {
					if held, err := afero.ReadDir(files, name); err == nil && len(held) > 0 {
						return &fs.PathError{Op: "remove", Path: name, Err: errBroken}
					}

					return files.Remove(name)
				}}
			}),
			fails:    []string{caseLinks},
			mentions: "removing a link to a directory that holds something",
		},
		{
			kind: "a link that leads nowhere, left out",
			driver: onLocal(func(files afero.Fs) afero.Fs {
				linker, _ := files.(afero.Linker)
				lstater, _ := files.(afero.Lstater)
				led := openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, readdir: func(n int) ([]os.FileInfo, error) {
						infos, err := file.Readdir(n)

						return slices.DeleteFunc(infos, func(info os.FileInfo) bool {
							return !isThere(files, path.Join(file.Name(), info.Name()))
						}), err
					}}
				})

				return linked{Fs: led, Linker: linker, Lstater: lstater, remove: files.Remove}
			}),
			fails:    []string{caseLinks},
			mentions: "dir/gone (link)",
		},
		{
			// As a listing straight from an SFTP server has it.
			kind: "a listing that holds the directory itself",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, names: func(n int) ([]string, error) {
						names, err := file.Readdirnames(n)

						if err != nil || n > 0 {
							return names, err
						}

						return append([]string{"."}, names...), nil
					}}
				})
			}),
			fails:    allCases(),
			mentions: "the walk never ends",
		},
		{
			kind: "a listing that makes up when a file changed",
			driver: memoryWith(func(files afero.Fs) afero.Fs {
				return openedWith(files, func(file afero.File, _ int) afero.File {
					return &fileCalls{File: file, readdir: func(n int) ([]os.FileInfo, error) {
						infos, err := file.Readdir(n)

						for i, info := range infos {
							infos[i] = timeless{info}
						}

						return infos, err
					}}
				})
			}),
			fails:    []string{caseKnown},
			mentions: "what Stat says of a.txt, and a listing",
		},
	}
}
