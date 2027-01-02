package filesystemtest_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/filesystem"
)

// goodDrivers returns drivers that keep the contract in ways of their own, which the suite has to take.
func goodDrivers() map[string]func(t *testing.T) filesystem.Driver {
	return map[string]func(t *testing.T) filesystem.Driver{
		"one that can do less": lesser,
		"one whose files can be cut and not extended": memoryWith(func(files afero.Fs) afero.Fs {
			return openedWith(files, func(file afero.File, _ int) afero.File {
				return &fileCalls{File: file, truncate: func(size int64) error {
					if info, err := file.Stat(); err == nil && size > info.Size() {
						return &fs.PathError{Op: "truncate", Path: file.Name(), Err: errors.ErrUnsupported}
					}

					return file.Truncate(size)
				}}
			})
		}),
		"one whose open files are as they were": memoryWith(snapshots),
		"one whose files may be closed once alone": memoryWith(func(files afero.Fs) afero.Fs {
			return openedWith(files, func(file afero.File, _ int) afero.File {
				return closesOnce{File: file, done: make(chan struct{})}
			})
		}),
		"one that takes longer to remove more": memoryWith(func(files afero.Fs) afero.Fs {
			return &calls{Fs: files, removeAll: func(name string) error {
				waited := afero.Walk(files, name, func(string, os.FileInfo, error) error {
					time.Sleep(5 * time.Millisecond)

					return nil
				})

				return errors.Join(waited, files.RemoveAll(name))
			}}
		}),
		"one on a system without the IDs the suite uses": memoryWith(func(files afero.Fs) afero.Fs {
			return &calls{Fs: files, chown: func(name string, _, _ int) error {
				if _, err := files.Stat(name); err != nil {
					return err
				}

				return &fs.PathError{Op: "chown", Path: name, Err: syscall.EINVAL}
			}}
		}),
		"one in a directory with the setgid bit": func(t *testing.T) filesystem.Driver {
			t.Helper()

			root := t.TempDir()
			require.NoError(t, os.Chmod(root, 0o777|fs.ModeSetgid))

			return filesystem.NewLocal(filesystem.LocalConfig{Root: root})
		},
		"one that's a linker and can't link": memoryWith(func(files afero.Fs) afero.Fs { return linkless{files} }),
		"one that stores what's appended once the file is closed": memoryWith(func(files afero.Fs) afero.Fs {
			return openedWith(files, func(file afero.File, flag int) afero.File {
				if flag&os.O_APPEND == 0 || flag&os.O_WRONLY == 0 {
					return file
				}

				return &keeping{File: file}
			})
		}),
	}
}

// slowDrivers returns drivers that keep the contract and take their time.
func slowDrivers() map[string]func(t *testing.T) filesystem.Driver {
	return map[string]func(t *testing.T) filesystem.Driver{
		"one whose every call takes a millisecond": slow,
		"one that reads one call at a time, at 10ms each": memoryWith(func(files afero.Fs) afero.Fs {
			var mu sync.Mutex

			// turn waits until no other call is under way, and takes the time of one. It returns what ends the call.
			turn := func() func() {
				mu.Lock()
				time.Sleep(10 * time.Millisecond)

				return mu.Unlock
			}

			return openedWith(files, func(file afero.File, _ int) afero.File {
				return &fileCalls{
					File: file,
					read: func(b []byte) (int, error) {
						defer turn()()

						return file.Read(b)
					},
					readAt: func(b []byte, off int64) (int, error) {
						defer turn()()

						return file.ReadAt(b, off)
					},
					seek: func(offset int64, whence int) (int64, error) {
						defer turn()()

						return file.Seek(offset, whence)
					},
				}
			})
		}),
	}
}

// slow is a driver whose every call takes a millisecond.
func slow(t *testing.T) filesystem.Driver {
	t.Helper()

	wait := func() { time.Sleep(time.Millisecond) }

	return memoryWith(func(files afero.Fs) afero.Fs {
		slowly := openedWith(files, func(file afero.File, _ int) afero.File {
			return &fileCalls{File: file, before: wait}
		})
		slowly.before = wait

		return slowly
	})(t)
}

// snapshots returns files whose open ones are as object storage has them: what's read is what was there on opening, and
// what's written is there once the file is closed.
func snapshots(files afero.Fs) afero.Fs {
	return &calls{Fs: files, openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
		if info, err := files.Stat(name); flag&os.O_APPEND != 0 || err == nil && info.IsDir() {
			return files.OpenFile(name, flag, perm)
		}

		// Whatever the flags ask for has to be allowed, and the file be there from now on.
		there, err := files.OpenFile(name, flag, perm)
		if err != nil {
			return nil, err
		}

		held, err := afero.ReadFile(files, name)
		if err != nil {
			return nil, err
		}

		apart, err := filesystem.NewMemory().Open(context.Background())
		if err != nil {
			return nil, err
		}

		if err = afero.WriteFile(apart, "held", held, 0o600); err != nil {
			return nil, err
		}

		if flag&(os.O_WRONLY|os.O_RDWR) == 0 {
			file, openErr := apart.Open("held")

			return &snapshot{File: file, name: name, stat: there.Stat, store: there.Close}, openErr
		}

		file, err := apart.OpenFile("held", flag&(os.O_WRONLY|os.O_RDWR), 0)

		return &snapshot{File: file, name: name, store: func() error {
			written, readErr := afero.ReadFile(apart, "held")
			if readErr != nil {
				return readErr
			}

			return errors.Join(there.Truncate(0), second(there.WriteAt(written, 0)), there.Close())
		}}, err
	}}
}

// snapshot is a file whose closing stores what was written.
type snapshot struct {
	fileCalls

	store func() error
}

func (s *snapshot) Close() error {
	if err := s.fileCalls.Close(); err != nil {
		return err
	}

	return s.store()
}

// keeping is a file that keeps what's written to it until it's closed.
type keeping struct {
	afero.File

	written []byte
}

func (k *keeping) Write(b []byte) (int, error) {
	k.written = append(k.written, b...)

	return len(b), nil
}

func (k *keeping) WriteString(s string) (int, error) { return k.Write([]byte(s)) }

func (k *keeping) Close() error {
	return errors.Join(second(k.File.Write(k.written)), k.File.Close())
}

// closesOnce is a file for which a second Close, which [io.Closer] says nothing of, is a mistake.
type closesOnce struct {
	afero.File

	done chan struct{}
}

func (c closesOnce) Close() error {
	close(c.done)

	return c.File.Close()
}

// second returns the error of a call that returns something besides.
func second(_ any, err error) error {
	return err
}

// linkless is a filesystem that's a linker and can't link, as afero's own are over one without links.
type linkless struct{ afero.Fs }

func (linkless) SymlinkIfPossible(oldname, newname string) error {
	return &os.LinkError{Op: "symlink", Old: oldname, New: newname, Err: afero.ErrNoSymlink}
}

// lesser is a driver that answers that it's unsupported to everything not every storage can do.
func lesser(*testing.T) filesystem.Driver {
	return altered{Driver: filesystem.NewMemory(), change: func(files afero.Fs) afero.Fs {
		unsupported := func(op, name string) error {
			return &fs.PathError{Op: op, Path: name, Err: errors.ErrUnsupported}
		}

		// Whether the new name is taken has to be settled with the rename.
		var mu sync.Mutex

		opened := openedWith(files, func(file afero.File, _ int) afero.File {
			return &fileCalls{
				File:     file,
				writeAt:  func([]byte, int64) (int, error) { return 0, unsupported("write", file.Name()) },
				truncate: func(int64) error { return unsupported("truncate", file.Name()) },
				sync:     func() error { return unsupported("sync", file.Name()) },
			}
		})

		return &calls{
			Fs: files,
			openFile: func(name string, flag int, perm os.FileMode) (afero.File, error) {
				if flag&os.O_APPEND != 0 {
					return nil, unsupported("open", name)
				}

				return opened.OpenFile(name, flag, perm)
			},
			chmod:   func(name string, _ os.FileMode) error { return unsupported("chmod", name) },
			chown:   func(name string, _, _ int) error { return unsupported("chown", name) },
			chtimes: func(name string, _, _ time.Time) error { return unsupported("chtimes", name) },
			rename: func(oldname, newname string) error {
				mu.Lock()
				defer mu.Unlock()

				old, err := files.Stat(oldname)
				if err != nil {
					return err
				}

				if _, err = files.Stat(newname); err == nil && !old.IsDir() {
					return unsupported("rename", newname)
				}

				return files.Rename(oldname, newname)
			},
		}
	}}
}
