package sshfilesystem_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/filesystem"
	"go.saifmahmud.name/pkg/ssh/sshfilesystem"
	"go.saifmahmud.name/pkg/testing/filesystemtest"
)

func TestTheContractHoldsOnAServerThatCanDoLess(t *testing.T) {
	t.Parallel()

	filesystemtest.Conformance(t, func(t *testing.T) filesystem.Driver {
		t.Helper()

		s := startServer(t)
		s.set(func(s *server) { s.lacks, s.most, s.follows = []string{posixRename}, 1000, whenThere })

		return build(t, s.linked(t), sshfilesystem.Settings{}, &logs{})
	})
}

func TestCreatingOverWhatsThereSaysSo(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")

	files, _ := over(t, s)

	_, err := files.OpenFile("a.txt", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	require.ErrorIs(t, err, fs.ErrExist)
	require.ErrorIs(t, files.Mkdir("a.txt", 0o700), fs.ErrExist)

	// A server can refuse a name where nothing is, too.
	s.when(fxMkdir, fail)

	err = files.Mkdir("new", 0o700)
	require.ErrorContains(t, err, "mkdir new: the server says")
	require.NotErrorIs(t, err, fs.ErrExist)
}

func TestAServerThatCantReplaceAFileIsUnsupported(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.set(func(s *server) { s.lacks = []string{posixRename} })
	s.put(t, "a.txt", "alpha")
	s.put(t, "b.txt", "beta")

	files, _ := over(t, s)

	require.ErrorIs(t, files.Rename("a.txt", "b.txt"), errors.ErrUnsupported)
	assert.Equal(t, "alpha", s.held(t, "a.txt"))
	assert.Equal(t, "beta", s.held(t, "b.txt"))

	s.when(fxRename, failExists)
	require.ErrorIs(t, files.Rename("a.txt", "b.txt"), errors.ErrUnsupported)
	s.on(func(packet) answer { return serve })

	require.NoError(t, files.Rename("a.txt", "c.txt"))
	assert.Equal(t, "alpha", s.held(t, "c.txt"))

	require.NoError(t, files.Mkdir("dir", 0o700))

	err := files.Rename("b.txt", "dir")
	require.Error(t, err)
	require.NotErrorIs(t, err, errors.ErrUnsupported, "a directory isn't replaced on any server")

	// What the server says why it refused isn't for want of the extension.
	s.when(fxRename, deny)

	err = files.Rename("b.txt", "c.txt")
	require.ErrorIs(t, err, fs.ErrPermission)
	require.NotErrorIs(t, err, errors.ErrUnsupported)
}

func TestANameUnderAFileIsMissing(t *testing.T) {
	t.Parallel()

	s := startServer(t) // It says only that it failed.
	s.put(t, "a.txt", "alpha")

	files, _ := over(t, s)

	for _, name := range []string{"a.txt/b.txt", "a.txt/b/c.txt"} {
		for what, call := range map[string]func() error{
			"open": func() error { return second(files.Open(name)) },
			"open to write": func() error {
				return second(files.OpenFile(name, os.O_WRONLY, 0))
			},
			"stat":    func() error { return second(files.Stat(name)) },
			"chmod":   func() error { return files.Chmod(name, 0o600) },
			"chown":   func() error { return files.Chown(name, 1, 1) },
			"chtimes": func() error { return files.Chtimes(name, time.Now(), time.Now()) },
			"remove":  func() error { return files.Remove(name) },
			"rename":  func() error { return files.Rename(name, "b.txt") },
		} {
			require.ErrorIs(t, call(), fs.ErrNotExist, "%s %s", what, name)
		}
	}
}

func TestALongNameCostsFewRequests(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	files, _ := over(t, s)

	require.NoError(t, files.MkdirAll("1/2/3/4/5/6", 0o700))
	s.put(t, "a.txt", "")

	// A file is in the way at each depth, with a few or with a great many names under it.
	for _, dir := range []string{"", "1/", "1/2/3/", "1/2/3/4/5/6/"} {
		s.put(t, dir+"file", "")

		for _, under := range []int{1, 2, 3, 1500} {
			name := dir + "file" + strings.Repeat("/x", under)

			for what, tc := range map[string]struct {
				call func() error
				want error
			}{
				"Stat":     {func() error { return second(files.Stat(name)) }, fs.ErrNotExist},
				"Open":     {func() error { return second(files.Open(name)) }, fs.ErrNotExist},
				"Chmod":    {func() error { return files.Chmod(name, 0o600) }, fs.ErrNotExist},
				"MkdirAll": {func() error { return files.MkdirAll(name, 0o700) }, syscall.ENOTDIR},
			} {
				s.forget()
				require.ErrorIs(t, tc.call(), tc.want, "%s of %d names under %sfile", what, under, dir)
				s.set(func(s *server) { assert.LessOrEqual(t, len(s.requests), 13, what) })
			}
		}
	}

	// A refusal of what's there, or that a parent doesn't explain, stays one.
	s.when(fxSetstat, fail)
	require.NotErrorIs(t, files.Chmod("1/2/3/4/5/6/file", 0o600), fs.ErrNotExist)

	s.on(func(p packet) answer {
		switch {
		case p.kind() == fxStat && strings.HasSuffix(p.text(), "1/2/3"):
			return deny
		case p.kind() == fxStat || p.kind() == fxSetstat:
			return fail
		default:
			return serve
		}
	})
	require.NotErrorIs(t, files.Chmod("1/2/3/4/5/6/file", 0o600), fs.ErrNotExist)

	s.on(func(packet) answer { return serve })

	// What's longer than any name the server takes isn't sent.
	s.forget()

	long := strings.Repeat("x/", 2048)
	require.ErrorIs(t, second(files.Stat(long)), syscall.ENAMETOOLONG)
	require.ErrorIs(t, files.Rename("a.txt", long), syscall.ENAMETOOLONG)
	s.set(func(s *server) { assert.Empty(t, s.requests) })

	// A loss while it asks about the parents is one.
	s.on(func(p packet) answer {
		switch p.kind() {
		case fxSetstat:
			return fail
		case fxStat:
			return endSession
		default:
			return serve
		}
	})
	requireLost(t, files.Chmod("1/2/file", 0o600))
}

// second returns the error of a call that returns something besides.
func second[T any](_ T, err error) error { return err }

func TestAnErrorNamesWhatTheDiskWasAskedFor(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")

	files, _ := over(t, s)
	require.NoError(t, files.MkdirAll("dir/sub", 0o700))

	for what, err := range map[string]error{
		"open missing":   second(files.Open("missing")),
		"open to write":  second(files.OpenFile("dir", os.O_WRONLY, 0)),
		"create":         second(files.Create("missing/b.txt")),
		"create over":    second(files.Create("dir")),
		"mkdir":          files.Mkdir("a.txt/b", 0o700),
		"mkdir all":      files.MkdirAll("a.txt/b", 0o700),
		"remove":         files.Remove("dir"),
		"remove missing": files.Remove("missing"),
		"remove all":     files.RemoveAll("a.txt/b"),
		"rename":         files.Rename("a.txt", "dir"),
		"rename tree":    files.Rename("dir", "dir/sub/dir"),
		"stat":           second(files.Stat("missing")),
		"chmod":          files.Chmod("missing", 0o600),
	} {
		require.Error(t, err, what)

		problem, isPathError := err.(*fs.PathError) //nolint:errorlint // It's what the disk returns.
		require.True(t, isPathError, "%s: %T", what, err)
		assert.False(t, filepath.IsAbs(problem.Path), what)
		assert.NotContains(t, err.Error(), s.home, what)
		assert.NotContains(t, err.Error(), "uploads", what)
	}
}

func TestTheServerDecidesANewFilesMode(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.when(fxSetstat, deny)

	files, _ := over(t, s)

	require.NoError(t, afero.WriteFile(files, "a.txt", []byte("alpha"), 0o600))
	require.NoError(t, files.Mkdir("dir", 0o700))
	require.NoError(t, files.MkdirAll("dir/sub/sub", 0o700))
	assert.Empty(t, s.sent(fxSetstat), "no mode is sent")
	assert.Equal(t, "alpha", s.held(t, "a.txt"))

	require.ErrorIs(t, files.Chmod("a.txt", 0o600), fs.ErrPermission)
	assert.Len(t, s.sent(fxSetstat), 1)
}

func TestOneBadCallDoesntEndADownload(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	contents := strings.Repeat("0123456789", 100_000)
	s.put(t, "large", contents)
	s.put(t, "secret", "")
	s.put(t, "a.txt", "alpha")
	s.on(func(p packet) answer {
		if p.kind() == fxOpen && strings.HasSuffix(p.text(), "secret") {
			return deny
		}

		return serve
	})

	files, _ := over(t, s)

	for what, bad := range map[string]func() error{
		"a file it may not read": func() error {
			err := second(files.Open("secret"))

			if !errors.Is(err, fs.ErrPermission) {
				return fmt.Errorf("%w: %w", sshfilesystem.ErrConnectionLost, err) // It fails below.
			}

			return err
		},
		"a directory where a file is": func() error { return files.MkdirAll("a.txt", 0o700) },
		"a name too long for a request": func() error {
			return files.Mkdir(strings.Repeat("x", 300<<10), 0o700)
		},
		"a new name too long for one": func() error {
			return files.Rename("a.txt", strings.Repeat("x", 300<<10))
		},
	} {
		file, err := files.Open("large")
		require.NoError(t, err)

		var (
			got    strings.Builder
			badErr error
		)

		n, err := io.Copy(&during{w: &got, do: func() { badErr = bad() }}, file)
		require.NoError(t, err, what)
		require.Error(t, badErr, what)
		require.NotErrorIs(t, badErr, sshfilesystem.ErrConnectionLost, what)
		assert.EqualValues(t, len(contents), n, what)
		assert.Equal(t, contents, got.String(), what)
		require.NoError(t, file.Close())
	}

	assert.Equal(t, 1, s.seen(), "the connection stays")
}

// during is a writer that calls do once something has been written to it.
type during struct {
	w  io.Writer
	do func()
}

// Write writes b.
func (d *during) Write(b []byte) (int, error) {
	n, err := d.w.Write(b)

	if d.do != nil {
		d.do()
		d.do = nil
	}

	return n, err
}

func TestMkdirAllNeverMakesTheRoot(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	files, _ := over(t, s)

	require.NoError(t, files.MkdirAll(".", 0o700))
	require.NoError(t, os.Remove(s.root)) // As when a volume isn't mounted any more.
	require.ErrorIs(t, files.MkdirAll("2027/01", 0o700), fs.ErrNotExist)
	require.NoDirExists(t, s.root)
}

func TestNothingMakesTheRoot(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	files, _ := over(t, s)

	for _, gone := range []bool{false, true} {
		if gone {
			require.NoError(t, os.Remove(s.root))
		}

		s.forget()
		require.ErrorIs(t, files.Mkdir(".", 0o700), fs.ErrExist)
		require.NoError(t, files.MkdirAll(".", 0o700))
		require.ErrorIs(t, second(files.Create(".")), syscall.EISDIR)
		require.ErrorIs(t, second(files.OpenFile(".", os.O_RDONLY|os.O_CREATE, 0o600)), syscall.EISDIR)
		require.ErrorIs(t, second(files.OpenFile(".", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)), fs.ErrExist)
		assert.Empty(t, s.sent(fxMkdir))
		assert.Empty(t, s.sent(fxOpen))
	}

	require.NoFileExists(t, s.root)
	require.NoDirExists(t, s.root)
}

func TestALinkedRootIsTheDirectoryItLeadsTo(t *testing.T) {
	t.Parallel()

	for _, follows := range []func(string) bool{never, whenThere} {
		s := startServer(t)
		s.set(func(s *server) { s.follows = follows })

		files := open(t, build(t, s.linked(t), sshfilesystem.Settings{}, &logs{}))
		require.NoError(t, files.Mkdir("dir", 0o700))
		s.put(t, "dir/a.txt", "")

		info, _, err := files.(afero.Lstater).LstatIfPossible(".")
		require.NoError(t, err)
		assert.True(t, info.IsDir())
		assert.Zero(t, info.Mode()&fs.ModeSymlink)
		assert.Equal(t, ".", info.Name())

		var walked, dirWalked []string

		require.NoError(t, afero.Walk(files, ".", func(name string, _ os.FileInfo, err error) error {
			walked = append(walked, name)

			return err
		}))
		require.NoError(t, afero.WalkDir(files, ".", func(name string, _ fs.DirEntry, err error) error {
			dirWalked = append(dirWalked, name)

			return err
		}))
		assert.Equal(t, []string{".", "dir", "dir/a.txt"}, walked)
		assert.Equal(t, walked, dirWalked)
	}
}

func TestRemoveAllTakesATreeThatJustWentForRemoved(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	files, _ := over(t, s)

	// Another caller removes the last of it as the driver looks at what the server wouldn't remove by name.
	for _, kind := range []byte{fxLstat, fxReadlink, fxOpendir} {
		require.NoError(t, files.MkdirAll("tree/sub", 0o700))
		s.on(func(p packet) answer {
			if p.kind() == kind {
				assert.NoError(t, os.RemoveAll(filepath.Join(s.root, "tree")))
			}

			return serve
		})
		require.NoError(t, files.RemoveAll("tree"), kind)
		require.NoDirExists(t, filepath.Join(s.root, "tree"))
	}
}

func TestRemoveAllTakesWhatsGoneMeanwhileForRemoved(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	files, _ := over(t, s)

	require.NoError(t, files.MkdirAll("tree/b", 0o700))

	for i := range 5 {
		s.put(t, fmt.Sprintf("tree/%d.txt", i), "")
	}

	s.on(func(p packet) answer {
		if strings.HasSuffix(string(p), "tree/1.txt") {
			_ = os.Remove(filepath.Join(s.root, "tree/1.txt"))
		}

		return serve
	})

	require.NoError(t, files.RemoveAll("tree"))
	require.NoDirExists(t, filepath.Join(s.root, "tree"), "the rest went too")
	require.NoError(t, files.RemoveAll("tree"))
}

func TestADirectoryIsListedFromItsStartAgain(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "")

	files, _ := over(t, s)

	dir, err := files.Open(".")
	require.NoError(t, err)

	names, err := dir.Readdirnames(-1)
	require.NoError(t, err)
	assert.Equal(t, []string{"a.txt"}, names)

	s.put(t, "b.txt", "")

	_, err = dir.Seek(0, io.SeekStart)
	require.NoError(t, err)

	names, err = dir.Readdirnames(-1)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"a.txt", "b.txt"}, names)

	info, err := dir.Stat()
	require.NoError(t, err)
	assert.Equal(t, ".", info.Name())
	assert.True(t, info.IsDir())

	require.ErrorIs(t, dir.Sync(), errors.ErrUnsupported)
	require.NoError(t, dir.Close())
	require.ErrorIs(t, dir.Close(), fs.ErrClosed)
	require.ErrorIs(t, second(dir.Readdir(1)), fs.ErrClosed)
	require.ErrorIs(t, second(dir.Stat()), fs.ErrClosed)
	require.ErrorIs(t, second(dir.Seek(0, io.SeekStart)), fs.ErrClosed)
}

// refusing has the server do a when it's asked to remove what's at a name that ends in suffix, and serve the rest.
func (s *server) refusing(suffix string, a answer) {
	s.on(func(p packet) answer {
		if (p.kind() == fxRemove || p.kind() == fxRmdir) && strings.HasSuffix(p.text(), suffix) {
			return a
		}

		return serve
	})
}

func TestALinkThatCantBeRemovedIsntMissing(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	files, _ := over(t, s)

	require.NoError(t, files.Mkdir("dir", 0o700))
	require.NoError(t, os.Symlink("nowhere", filepath.Join(s.root, "dir", "broken")))

	for _, follows := range []func(string) bool{never, whenThere, always} {
		for _, refusal := range []answer{fail, deny} {
			s.set(func(s *server) { s.follows = follows })
			s.refusing("", refusal)

			for what, err := range map[string]error{
				"remove":                files.Remove("dir/broken"),
				"remove all":            files.RemoveAll("dir/broken"),
				"remove all around one": files.RemoveAll("dir"),
			} {
				require.Error(t, err, what)
				require.NotErrorIs(t, err, fs.ErrNotExist, what)
				require.NotErrorIs(t, err, sshfilesystem.ErrConnectionLost, what)
				assert.Equal(t, refusal == deny, errors.Is(err, fs.ErrPermission), "%s: %s", what, err)
			}

			s.on(func(packet) answer { return serve })
			require.ErrorIs(t, files.Remove("missing"), fs.ErrNotExist)
			require.NoError(t, files.RemoveAll("missing"))
		}
	}

	require.NoError(t, files.Remove("dir/broken"))
	require.NoError(t, files.RemoveAll("dir"))
	assert.Equal(t, 1, s.seen(), "the connection stays")
}

func TestRemoveAllNeverFollowsALink(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	files, _ := over(t, s)

	require.NoError(t, files.MkdirAll("keep/sub", 0o700))
	require.NoError(t, files.Mkdir("tree", 0o700))
	s.put(t, "keep/precious", "alpha")
	s.put(t, "keep/sub/too", "beta")

	for _, follows := range []func(string) bool{never, whenThere, always} {
		for _, link := range []string{"link", "tree/link"} {
			require.NoError(t, os.Symlink(filepath.Join(s.root, "keep"), filepath.Join(s.root, link)))
			s.set(func(s *server) { s.follows = follows })

			for _, refusal := range []answer{fail, deny} {
				s.refusing("link", refusal)

				err := files.RemoveAll(link)
				require.Error(t, err)
				require.NotErrorIs(t, err, fs.ErrNotExist)
				assert.Equal(t, "alpha", s.held(t, "keep/precious"))
				assert.Equal(t, "beta", s.held(t, "keep/sub/too"))
			}

			s.on(func(packet) answer { return serve })
			require.NoError(t, files.RemoveAll(link))
			assert.NoFileExists(t, filepath.Join(s.root, link))
			assert.Equal(t, "alpha", s.held(t, "keep/precious"))
			assert.Equal(t, "beta", s.held(t, "keep/sub/too"))
		}
	}

	// A directory that holds something still goes, with its links and not what they lead to.
	require.NoError(t, os.Symlink(filepath.Join(s.root, "keep"), filepath.Join(s.root, "tree", "link")))
	require.NoError(t, files.RemoveAll("tree"))
	assert.NoDirExists(t, filepath.Join(s.root, "tree"))
	assert.Equal(t, "alpha", s.held(t, "keep/precious"))

	// What's refused and isn't a directory is there still.
	s.refusing("precious", fail)
	require.Error(t, files.RemoveAll("keep/precious"))
	require.Error(t, files.RemoveAll("keep"))
	assert.Equal(t, "alpha", s.held(t, "keep/precious"))
}

func TestAPartOfAListingIsTheCallers(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	files, _ := over(t, s)

	for _, name := range []string{"a", "b", "c"} {
		s.put(t, name, "")
	}

	dir, err := files.Open(".")
	require.NoError(t, err)

	var names []string

	for range 3 {
		part, readErr := dir.Readdir(1)
		require.NoError(t, readErr)

		names = append(names, part[0].Name())
		_ = append(part, part[0]) // It mustn't be where the next one is kept.
	}

	assert.ElementsMatch(t, []string{"a", "b", "c"}, names)
}

// requireTimes requires that the last change of times it was sent was to these two, and forgets what it was sent.
func (s *server) requireTimes(t *testing.T, accessed, modified time.Time) {
	t.Helper()

	sent := s.sent(fxSetstat)
	require.NotEmpty(t, sent)

	last := sent[len(sent)-1]
	assert.EqualValues(t, accessed.Unix(), binary.BigEndian.Uint32(last[len(last)-8:]))
	assert.EqualValues(t, modified.Unix(), binary.BigEndian.Uint32(last[len(last)-4:]))
	s.forget()
}

func TestTimesTheProtocolCantCarry(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")

	files, _ := over(t, s)
	first, last := time.Unix(0, 0), time.Unix(math.MaxUint32, 0)
	accessed, modified := time.Date(2020, 1, 2, 3, 4, 5, 6, time.UTC), time.Date(2021, 6, 7, 8, 9, 10, 11, time.UTC)

	require.NoError(t, files.Chtimes("a.txt", accessed, modified))
	s.requireTimes(t, accessed, modified)

	// A zero time leaves that one as it is, as the os package has it. This server says that a file was last accessed when it
	// was modified.
	require.NoError(t, files.Chtimes("a.txt", first, time.Time{}))
	s.requireTimes(t, first, modified)
	require.NoError(t, files.Chtimes("a.txt", time.Time{}, last))
	s.requireTimes(t, modified, last)

	require.NoError(t, files.Chtimes("a.txt", time.Time{}, time.Time{}))
	require.ErrorIs(t, files.Chtimes("missing", time.Time{}, time.Time{}), fs.ErrNotExist)
	require.ErrorIs(t, files.Chtimes("missing", time.Time{}, modified), fs.ErrNotExist)

	for _, beyond := range []time.Time{first.Add(-1), last.Add(time.Second), time.Time{}.Add(1)} {
		require.ErrorIs(t, files.Chtimes("a.txt", beyond, modified), errors.ErrUnsupported)
		require.ErrorIs(t, files.Chtimes("a.txt", accessed, beyond), errors.ErrUnsupported)
		require.ErrorIs(t, files.Chtimes("a.txt", time.Time{}, beyond), errors.ErrUnsupported)
	}

	assert.Empty(t, s.sent(fxSetstat), "nothing is changed")

	info, err := files.Stat("a.txt")
	require.NoError(t, err)
	assert.True(t, last.Equal(info.ModTime()), info.ModTime())
}

func TestARefusalSaysWhatTheServerDid(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")
	s.when(fxSetstat, fail)

	files, _ := over(t, s)

	for says, passedOn := range map[string]bool{
		"Disk quota exceeded":                 true,
		`The "gold" plan is full` + "\r\n":    true,
		"/srv/uploads/a.txt is in use":        false,
		`C:\srv\uploads\a.txt is in use`:      false,
		`\\files\uploads\a.txt is in use`:     false,
		`a.txt is on a server at \ with none`: false,
	} {
		s.set(func(s *server) { s.says = says })

		err := files.Chmod("a.txt", 0o600)
		require.ErrorContains(t, err, "chmod a.txt: the server says: ")
		assert.Equal(t, passedOn, strings.Contains(err.Error(), strconv.Quote(says)), err)
		assert.Equal(t, !passedOn, strings.HasSuffix(err.Error(), "says: "+sftp.ErrSSHFxFailure.Error()), err)
	}
}

func TestALinkIsDescribedAsItself(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	files, _ := over(t, s)

	require.NoError(t, files.MkdirAll("kept/sub", 0o700))
	require.NoError(t, files.Mkdir("tree", 0o700))
	s.put(t, "kept/a.txt", "")
	s.put(t, "tree/b.txt", "")

	for name, target := range map[string]string{"other": "../kept", "up": "..", "gone": "../nowhere"} {
		require.NoError(t, os.Symlink(target, filepath.Join(s.root, "tree", name)))
	}

	lstater, ok := files.(afero.Lstater)
	require.True(t, ok)

	for _, follows := range []func(string) bool{never, whenThere} {
		s.set(func(s *server) { s.follows = follows })

		for name, link := range map[string]bool{"tree": false, "tree/other": true, "tree/up": true, "tree/gone": true} {
			info, asked, err := lstater.LstatIfPossible(name)
			require.NoError(t, err, name)
			assert.True(t, asked, name)
			assert.Equal(t, filepath.Base(name), info.Name())
			assert.Equal(t, !link, info.IsDir(), name)
			assert.Equal(t, link, info.Mode()&fs.ModeSymlink != 0, name)
			assert.Equal(t, !link, info.Mode().IsDir(), name)
		}

		s.forget()

		var walked []string

		require.NoError(t, afero.Walk(files, ".", func(name string, _ os.FileInfo, err error) error {
			walked = append(walked, name)

			return err
		}))
		assert.Equal(t, []string{
			".", "kept", "kept/a.txt", "kept/sub", "tree", "tree/b.txt", "tree/gone", "tree/other", "tree/up",
		}, walked)

		// One more request for each below the root that's said to be a directory, and none for the rest.
		said := 3

		if follows(s.root) {
			said += 2
		}

		assert.Len(t, s.sent(fxReadlink), said)
	}

	s.when(fxReadlink, endSession)

	_, _, err := lstater.LstatIfPossible("tree")
	requireLost(t, err)
}

func TestCreatingWhereSomethingHasJustGone(t *testing.T) {
	t.Parallel()

	for what, tc := range map[string]struct {
		kind   byte
		create func(files afero.Fs) error
	}{
		"creating a file": {fxOpen, func(files afero.Fs) error {
			return second(files.OpenFile("new", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600))
		}},
		"making a directory":  {fxMkdir, func(files afero.Fs) error { return files.Mkdir("new", 0o700) }},
		"making one for more": {fxMkdir, func(files afero.Fs) error { return files.MkdirAll("new", 0o700) }},
	} {
		s := startServer(t)
		files, _ := over(t, s)
		at := filepath.Join(s.root, "new")
		must := func(err error) { assert.NoError(t, err, what) } // The server calls it, which can't end the test.

		// It's there as the server is asked to make it, and has gone once the driver looks.
		s.on(func(p packet) answer {
			switch {
			case p.kind() == tc.kind && len(s.sent(tc.kind)) == 1:
				must(os.Mkdir(at, 0o700))
			case p.kind() == fxLstat:
				must(os.Remove(at))
			}

			return serve
		})
		require.NoError(t, tc.create(files), what)
		assert.Len(t, s.sent(tc.kind), 2, what)
		require.NoError(t, files.Remove("new"))

		// A server that's out of room answers the same, and is asked a few times at most.
		for _, a := range []answer{fail, failExists} {
			s.when(tc.kind, a)
			s.forget()

			err := tc.create(files)
			require.ErrorContains(t, err, ": the server says: ", what)
			require.NotErrorIs(t, err, fs.ErrExist, what)
			assert.Len(t, s.sent(tc.kind), 5, what)
		}

		// A refusal that says why is taken at its word, and a loss is never asked again.
		s.when(tc.kind, deny)
		s.forget()
		require.ErrorIs(t, tc.create(files), fs.ErrPermission, what)
		assert.Len(t, s.sent(tc.kind), 1, what)

		for _, lostBy := range []byte{tc.kind, fxLstat} {
			s.on(func(p packet) answer {
				switch p.kind() {
				case lostBy:
					return endSession
				case tc.kind:
					return fail
				default:
					return serve
				}
			})
			s.forget()
			requireLost(t, tc.create(files))
			assert.Len(t, s.sent(tc.kind), 1, what)
		}
	}
}

func TestANamedPipeIsntOpenedToRead(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")
	require.NoError(t, syscall.Mkfifo(filepath.Join(s.root, "pipe"), 0o600))
	require.NoError(t, os.Symlink("pipe", filepath.Join(s.root, "link")))

	// A server that waits in it for a writer wouldn't stop.
	t.Cleanup(func() {
		if pipe, err := os.OpenFile(filepath.Join(s.root, "pipe"), os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = pipe.Close()
		}
	})

	files, _ := over(t, s)

	for _, name := range []string{"pipe", "link"} {
		s.forget()

		var err error

		requireEnds(t, name, func() { err = second(files.Open(name)) })
		require.ErrorIs(t, err, errors.ErrUnsupported)
		assert.Empty(t, s.sent(fxOpen), "the server would wait in it for a writer, and answer nobody")
		assert.Len(t, s.sent(fxStat), 1)
	}

	s.forget()

	got, err := afero.ReadFile(files, "a.txt")
	require.NoError(t, err)
	assert.Equal(t, "alpha", string(got))
	assert.Len(t, s.sent(fxStat), 1, "nothing more is asked about a file")
}

func TestMakingParentsNeverSaysThatSomethingIsThere(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	files, _ := over(t, s)

	s.put(t, "a.txt", "")
	require.NoError(t, os.Symlink("nowhere", filepath.Join(s.root, "link")))

	// Whoever stores a file once, and makes its parents first, would take it for stored.
	for _, name := range []string{"a.txt", "a.txt/sub", "link", "link/sub", "link/sub/sub"} {
		err := files.MkdirAll(name, 0o700)
		require.ErrorIs(t, err, syscall.ENOTDIR, name)
		require.NotErrorIs(t, err, fs.ErrExist, name)
	}

	// Another caller makes each just before the server is asked for it.
	s.on(func(p packet) answer {
		if p.kind() == fxMkdir {
			_ = os.Mkdir(p.text(), 0o700)
		}

		return serve
	})
	require.NoError(t, files.MkdirAll("one/two/three", 0o700))
	require.DirExists(t, filepath.Join(s.root, "one/two/three"))
}

func TestWritesThatHaveToBeOnDiskAreUnsupported(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.put(t, "a.txt", "alpha")

	files, _ := over(t, s)
	s.forget()

	for _, flag := range []int{os.O_RDONLY, os.O_WRONLY, os.O_RDWR | os.O_CREATE | os.O_TRUNC, os.O_WRONLY | os.O_APPEND} {
		_, err := files.OpenFile("a.txt", flag|os.O_SYNC, 0o600)
		require.ErrorIs(t, err, errors.ErrUnsupported)
		require.ErrorContains(t, err, "open a.txt: ")
	}

	s.set(func(s *server) { assert.Empty(t, s.requests) })
	assert.Equal(t, "alpha", s.held(t, "a.txt"))
}

func TestRemoveAllGoesOnPastWhatStays(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root may write to any directory")
	}

	s := startServer(t)
	files, _ := over(t, s)

	beside := t.TempDir()
	local, err := filesystem.NewLocal(filesystem.LocalConfig{Root: beside}).Open(t.Context())
	require.NoError(t, err)

	// left returns what's under the root of a disk.
	left := func(root string) []string {
		var names []string

		require.NoError(t, filepath.WalkDir(root, func(name string, _ fs.DirEntry, err error) error {
			names = append(names, strings.TrimPrefix(name, root))

			return err
		}))

		return names
	}

	// Two directories can't be written to, one of them further down.
	for _, root := range []string{s.root, beside} {
		for _, dir := range []string{"d/a", "d/b/stays", "d/b/x", "d/b/y/z", "d/c"} {
			require.NoError(t, os.MkdirAll(filepath.Join(root, dir), 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(root, dir, "file"), nil, 0o600))
		}

		for _, dir := range []string{"d/a", "d/b/stays"} {
			require.NoError(t, os.Chmod(filepath.Join(root, dir), 0o500))
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, dir), 0o700) })
		}
	}

	s.forget()
	require.ErrorIs(t, files.RemoveAll("d"), fs.ErrPermission)
	require.ErrorIs(t, local.RemoveAll("d"), fs.ErrPermission)
	assert.Equal(t, []string{
		"", "/d", "/d/a", "/d/a/file", "/d/b", "/d/b/stays", "/d/b/stays/file",
	}, left(s.root))
	assert.Equal(t, left(beside), left(s.root))

	// What still holds something is asked for once, by name, before anything is known of it.
	for _, p := range s.sent(fxRmdir) {
		assert.NotContains(t, []string{s.root + "/d/a", s.root + "/d/b", s.root + "/d/b/stays"}, p.text())
	}
}

func TestRemoveAllReturnsTheFirstError(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	files, _ := over(t, s)

	require.NoError(t, files.Mkdir("d", 0o700))

	for _, name := range []string{"a", "b", "c", "e"} {
		s.put(t, "d/"+name, "")
	}

	// Whichever two come first stay, the first of them for a reason of its own.
	answers := map[string]answer{}

	s.on(func(p packet) answer {
		if p.kind() != fxRemove && p.kind() != fxRmdir || !strings.Contains(p.text(), "/d/") {
			return serve
		}

		if _, asked := answers[p.text()]; !asked {
			answers[p.text()] = []answer{deny, fail, serve, serve}[len(answers)]
		}

		return answers[p.text()]
	})

	err := files.RemoveAll("d")
	require.ErrorIs(t, err, fs.ErrPermission)
	require.NotErrorIs(t, err, sshfilesystem.ErrConnectionLost)

	infos, err := afero.ReadDir(files, "d")
	require.NoError(t, err)
	assert.Len(t, infos, 2, "the others went")

	// A loss ends it at once, and is what it says, whatever was refused before.
	for _, name := range []string{"a", "b", "c", "e"} {
		s.put(t, "d/"+name, "")
	}

	clear(answers)
	s.forget()
	s.on(func(p packet) answer {
		if p.kind() != fxRemove && p.kind() != fxRmdir || !strings.Contains(p.text(), "/d/") {
			return serve
		}

		if _, asked := answers[p.text()]; !asked {
			answers[p.text()] = []answer{deny, endSession}[len(answers)]
		}

		return answers[p.text()]
	})
	requireLost(t, files.RemoveAll("d"))
	assert.Len(t, answers, 2, "nothing is asked for after it")
	s.on(func(packet) answer { return serve })

	infos, err = afero.ReadDir(files, "d")
	require.NoError(t, err)
	assert.Len(t, infos, 4)
}
