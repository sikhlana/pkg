package filesystemtest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing/iotest"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/filesystem"
)

const (
	// callers is how many calls the suite makes at once to one name.
	callers = 10

	// sharingFor is how long racers make calls to one open file, so that some are made between two parts of another. Each makes
	// leastRounds of them where a call takes its time, and rounds where it takes none.
	sharingFor  = 20 * time.Millisecond
	leastRounds = 20
	rounds      = 20_000

	// writers is how many goroutines each write a file of their own.
	writers = 100

	// many is how many files the suite's largest directory holds: more than storage that lists a page at a time, or removes
	// one, has in it.
	many = 1_100

	// replacements is how often a file is replaced with each of those who look at it looking in between, and replacingFor
	// how long it's replaced after that as fast as it goes, for a gap to show in a storage that takes no time at all.
	replacements = 20
	replacingFor = 500 * time.Millisecond

	// racers is how many goroutines go from name to name to see whether two of them are ever first at one, or from offset to
	// offset in one open file, and racingFor how long the first takes. In a storage that looks before it creates, and takes no time at all, that happens at one name in some hundreds.
	// mostRaces is how many they try at most.
	racers    = 3
	racingFor = 50 * time.Millisecond
	mostRaces = 5_000

	// lookers is how many goroutines ask about a file while it's replaced, besides the one that reads it.
	lookers = 2

	// replacing is what the output calls renaming one file over another where that isn't supported.
	replacing = "replacing a file by renaming"
)

// opensAgain checks that a driver works though the context it was opened with has ended, which it has by the time a disk
// is open, and that it can be opened again after it closed.
func (s *subject) opensAgain() {
	s.write(aFile, alpha)
	s.holds(aFile, alpha)

	s.stop()
	s.refuses("reading from a closed disk", refusal{
		is: filesystem.ErrNotStarted, call: func() error { return second(s.ReadFile(aFile)) },
	})

	s.start()
	s.write(bFile, beta)
	s.holds(bFile, beta)
	s.stop()

	// A context that has ended doesn't keep the driver from releasing what it has, which shows when it opens again. What
	// Close returns then is the driver's to say.
	s.must("opening the driver", func() error {
		return s.within(func(ctx context.Context) error { return second(s.driver.Open(ctx)) })
	})

	err := s.call("closing the driver on a context that has ended", func() error {
		ctx, cancel := context.WithCancel(s.t.Context())
		cancel()

		return s.driver.Close(ctx)
	})
	if err != nil {
		s.t.Logf("closing on a context that has ended: %v", err)
	}

	s.start()
	s.write("c.txt", alpha)
	s.holds("c.txt", alpha)
}

// namesMeanTheSame checks that a name is relative to the root however it's written, that odd ones come back as they were
// given, and that none leads out.
func (s *subject) namesMeanTheSame() {
	s.write("reports/may.csv", "figures")

	for _, name := range []string{"/reports/may.csv", "./reports//may.csv", "a/../reports/./may.csv"} {
		s.holds(name, "figures")
	}

	odd := []string{
		"..data",
		"...",
		"-rf",
		"a b",
		"100%",
		"%41",
		"#1?",
		"[x]",
		"*",
		"a&b=c",
		"\u00e9t\u00e9",
		"\u65e5\u672c",
		`a\b`,
		"a:b",
		"~",
		"UPPER",
		" before",
		"after ",
		"dot.",
		"tab\t",
		"two\nlines",
		`"$(quoted)'`,
	}

	for _, name := range odd {
		s.write("odd/"+name, name)
	}

	for _, name := range odd {
		s.holds("odd/"+name, name)
	}

	slices.Sort(odd)
	require.Equal(s.t, odd, s.list("odd"), "a listing gives each name back as it was")

	for _, name := range odd {
		require.Equal(
			s.t,
			name,
			s.describe("odd/"+name).Name(),
			"what describes a file has the last element of its name",
		)
	}

	for _, name := range []string{"../reports/may.csv", "/../reports/may.csv", "", "a\x00b"} {
		s.refuses(fmt.Sprintf("reading %q", name), refusal{
			is: fs.ErrInvalid, call: func() error { return second(s.ReadFile(name)) },
		})
	}

	require.True(s.t, s.describe("/").IsDir(), "the root is a directory")
	s.keeps(map[string]refusal{
		"removing everything under the root": {is: fs.ErrInvalid, call: func() error { return s.RemoveAll("/") }},
		"renaming the root": {
			is:   fs.ErrInvalid,
			call: func() error { return s.Rename("/", "odd/root") },
		},
	})

	// A system may refuse a name that isn't UTF-8, and one that's taken is that name and no other.
	const latin = "latin/caf\xe9"

	s.mkdir("latin")

	err := s.call("writing a file whose name isn't UTF-8", func() error {
		return s.WriteFile(latin, []byte(latin), fileMode)
	})
	if err != nil {
		s.t.Logf("a name that isn't UTF-8 is refused: %v", err)
		require.Empty(s.t, s.list("latin"), "a name was refused, and something is there")

		return
	}

	s.holds(latin, latin)
	require.Equal(s.t, []string{"caf\xe9"}, s.list("latin"), "a listing gives back a name that isn't UTF-8")
}

// nameCanBeGivenBack checks that a file reports the name it was opened by.
func (s *subject) nameCanBeGivenBack() {
	s.write("a/b.txt", alpha)

	nameOf := func(what string, open func() (afero.File, error)) string {
		var file afero.File

		s.must("opening "+what, func() error {
			var err error

			file, err = open()

			return err
		})
		s.must("closing "+what, file.Close)

		return file.Name()
	}

	for what, open := range map[string]func() (afero.File, error){
		"a file with Create":   func() (afero.File, error) { return s.Create("/a/b.txt") },
		"a file with Open":     func() (afero.File, error) { return s.Open("a//b.txt") },
		"a file with OpenFile": func() (afero.File, error) { return s.OpenFile("./a/b.txt", os.O_RDWR, 0) },
	} {
		require.Equal(s.t, "a/b.txt", nameOf(what, open), what)
	}

	require.Equal(s.t, "a", nameOf("a directory", func() (afero.File, error) { return s.Open("/a") }))
	require.Equal(s.t, ".", nameOf("the root", func() (afero.File, error) { return s.Open("/") }))

	temporary := nameOf("a temporary file", func() (afero.File, error) { return s.TempFile("a", "b") })
	require.Equal(s.t, "a", path.Dir(temporary), "where a temporary file is")
	s.must("removing a file by the name it reports", func() error { return s.Remove(temporary) })
	require.Equal(s.t, []string{bFile}, s.list("a"))
}

// missingIsReported checks the error for what isn't there, and the answer to whether it is.
func (s *subject) missingIsReported() {
	s.write(aFile, alpha)
	s.write("dir/b.txt", beta)

	// Nothing is under a file either, whatever the system beneath has for it.
	for _, name := range []string{"missing", "dir/missing", "missing/too", "a.txt/under", "dir/b.txt/under/it"} {
		missing := func(call func() error) refusal { return refusal{is: fs.ErrNotExist, call: call} }
		changing := func(call func() error) refusal {
			return refusal{is: fs.ErrNotExist, call: call, orUnsupported: true}
		}

		s.keeps(map[string]refusal{
			"opening " + name:          missing(func() error { return second(s.Open(name)) }),
			"opening to write " + name: missing(func() error { return second(s.OpenFile(name, os.O_RDWR, 0)) }),
			"reading " + name:          missing(func() error { return second(s.ReadFile(name)) }),
			"listing " + name:          missing(func() error { return second(s.ReadDir(name)) }),
			"describing " + name:       missing(func() error { return second(s.Stat(name)) }),
			"describing, as a link " + name: missing(func() error {
				_, _, err := s.LstatIfPossible(name)

				return err
			}),
			"removing " + name:               missing(func() error { return s.Remove(name) }),
			"renaming " + name:               missing(func() error { return s.Rename(name, "elsewhere") }),
			"renaming to itself " + name:     missing(func() error { return s.Rename(name, name) }),
			"renaming to a file " + name:     missing(func() error { return s.Rename(name, aFile) }),
			"changing the mode of " + name:   changing(func() error { return s.Chmod(name, fileMode) }),
			"changing the times of " + name:  changing(func() error { return s.Chtimes(name, longAgo(), longAgo()) }),
			"changing the owners of " + name: changing(func() error { return s.Chown(name, 1, 1) }),
		})
	}

	type answer struct{ exists, isDir bool }

	for name, want := range map[string]answer{
		"missing": {}, "missing/too": {}, "a.txt/under": {}, "a.txt/under/it": {}, "dir/b.txt/c": {},
		aFile: {exists: true}, aDir: {exists: true, isDir: true}, "/": {exists: true, isDir: true},
	} {
		var got answer

		s.must("asking whether "+name+" exists", func() error {
			var err, dirErr error

			got.exists, err = s.Exists(name)
			got.isDir, dirErr = s.DirExists(name)

			return errors.Join(err, dirErr)
		})
		require.Equal(s.t, want, got, name)
	}
}

// nothingWithoutItsParent checks what happens without a parent directory: an error, or its parents made where that's
// what was asked for.
func (s *subject) nothingWithoutItsParent() {
	s.write(aFile, alpha)
	s.write("dir/b.txt", beta)

	orphan := func(call func() error) refusal { return refusal{is: fs.ErrNotExist, call: call} }

	s.keeps(map[string]refusal{
		"creating a file with no parent": orphan(func() error { return second(s.Create("2027/a.txt")) }),
		"opening a file to create it with no parent": orphan(func() error {
			return second(s.OpenFile("2027/01/a.txt", os.O_WRONLY|os.O_CREATE, fileMode))
		}),
		"writing a file with no parent": orphan(func() error {
			return s.WriteFile("2027/01/a.txt", []byte("x"), fileMode)
		}),
		"making a directory with no parent":    orphan(func() error { return s.Mkdir("2027/01", dirMode) }),
		"renaming a file to one with none":     orphan(func() error { return s.Rename(aFile, "2027/a.txt") }),
		"renaming a tree to one with none":     orphan(func() error { return s.Rename(aDir, "2027/dir") }),
		"a temporary file in a missing parent": orphan(func() error { return second(s.TempFile("2027", "a")) }),
	})

	s.write("2027/01/a.txt", "new")
	s.must("writing a new file from a reader", func() error {
		return s.SafeWriteReader("2028/01/a.txt", &body{left: "newer"})
	})
	s.must("making a directory with its parents", func() error { return s.MkdirAll("2029/01/02", dirMode) })

	require.Equal(s.t, map[string]string{
		aFile: alpha, aDir: aDirectory, "dir/b.txt": beta,
		"2027": aDirectory, "2027/01": aDirectory, "2027/01/a.txt": "new",
		"2028": aDirectory, "2028/01": aDirectory, "2028/01/a.txt": "newer",
		"2029": aDirectory, "2029/01": aDirectory, "2029/01/02": aDirectory,
	}, s.tree())
}

// nothingUnderAFile checks that a file is never taken for a directory. An error that says something is there already would
// have whoever stores a file take it for stored.
func (s *subject) nothingUnderAFile() {
	s.write(aFile, alpha)
	s.write("dir/b.txt", beta)

	creating := func(call func() error) refusal { return refusal{not: fs.ErrExist, call: call} }

	s.keeps(map[string]refusal{
		"creating a file under one": creating(func() error { return second(s.Create("a.txt/b.txt")) }),
		"creating a file under one exclusively": creating(func() error {
			return second(s.OpenFile("a.txt/b.txt", os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode))
		}),
		"writing a file under one": creating(func() error {
			return s.WriteFile("a.txt/b.txt", []byte("x"), fileMode)
		}),
		"writing a file under one from a reader": creating(func() error {
			return s.WriteReader("a.txt/b.txt", &body{left: "x"})
		}),
		"writing a new file under one from a reader": creating(func() error {
			return s.SafeWriteReader("a.txt/b.txt", &body{left: "x"})
		}),
		"making a directory under a file":  creating(func() error { return s.Mkdir("a.txt/b", dirMode) }),
		"making directories under a file":  creating(func() error { return s.MkdirAll("a.txt/b/c", dirMode) }),
		"making directories where one is":  creating(func() error { return s.MkdirAll(aFile, dirMode) }),
		"renaming a file to under another": creating(func() error { return s.Rename("dir/b.txt", "a.txt/b.txt") }),
		"renaming a tree to under a file":  creating(func() error { return s.Rename(aDir, "a.txt/dir") }),
		"listing a file":                   {call: func() error { return second(s.ReadDir(aFile)) }},
	})

	// An end would be a directory's that holds nothing.
	file := s.open(aFile, os.O_RDONLY)

	for how, list := range file.listings() {
		for _, n := range []int{1, 0, -1} {
			s.refuses(fmt.Sprintf("listing a file with %s(%d)", how, n), refusal{
				not: io.EOF, call: func() error { return second(list(n)) },
			})
		}
	}
}

// createsExclusively checks that only what isn't there can be created exclusively, and only once.
func (s *subject) createsExclusively() {
	s.write(aFile, alpha)
	s.write("dir/b.txt", beta)

	exclusive := func(name string) error {
		file, err := s.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
		if err != nil {
			return err
		}

		return file.Close()
	}

	taken := func(call func() error) refusal { return refusal{is: fs.ErrExist, call: call} }

	s.keeps(map[string]refusal{
		"creating a file that's there":     taken(func() error { return exclusive(aFile) }),
		"creating a file over a directory": taken(func() error { return exclusive(aDir) }),
		"writing a new file that's there": taken(func() error {
			return s.SafeWriteReader(aFile, &body{left: "x"})
		}),
		"making a directory that's there": taken(func() error { return s.Mkdir(aDir, dirMode) }),
		"making a directory over a file":  taken(func() error { return s.Mkdir(aFile, dirMode) }),
		"making the root":                 taken(func() error { return s.Mkdir("/", dirMode) }),
	})

	shared := map[string]string{}

	for what, create := range map[string]func(name string) error{
		"creating a file":    func(name string) error { return exclusive("lock-" + name) },
		"making a directory": func(name string) error { return s.Mkdir("dir-"+name, dirMode) },
		"writing a new file": func(name string) error { return s.SafeWriteReader("new-"+name, &body{left: "x"}) },
	} {
		if most := s.mostFirst(what+" from many callers at once", create); most != 1 {
			shared[what] = fmt.Sprintf("%d callers were first at one name", most)
		}
	}

	require.Empty(s.t, shared, "of several callers that create one name at once, one is first")
}

// mostFirst has racers create one name after another with create, all of them each name and at the same moment, and returns
// how many were first at the name that had most. The others have to be told that something is there.
func (s *subject) mostFirst(what string, create func(name string) error) int64 {
	s.t.Helper()

	// Whoever is done, or is left behind by a call that never returns, isn't waited for any longer.
	ctx, done := context.WithTimeout(s.t.Context(), racingFor)
	defer done()

	var (
		firsts  [mostRaces]atomic.Int64
		arrived atomic.Int64
	)

	errs := s.each(what, racers, func(int) error {
		defer done()

		for i := range firsts {
			for arrived.Add(1); arrived.Load() < int64(racers*(i+1)); runtime.Gosched() {
				if i > 0 && ctx.Err() != nil {
					return nil
				}
			}

			err := create(strconv.Itoa(i))
			if err == nil {
				firsts[i].Add(1)
			} else if !errors.Is(err, fs.ErrExist) {
				return err
			}
		}

		return nil
	})
	require.NoError(s.t, errors.Join(errs...), "%s, for one that isn't first", what)

	most := int64(0)

	for i := range firsts {
		most = max(most, firsts[i].Load())
	}

	return most
}

// directoryIsNoFile checks that a directory isn't read or written as a file, and isn't removed with what it holds.
func (s *subject) directoryIsNoFile() {
	s.write("reports/a.txt", alpha)

	// Whatever fails doesn't say that the directory isn't there.
	failing := func(call func() error) refusal { return refusal{not: fs.ErrNotExist, call: call} }

	opening := func(name string, flag int) refusal {
		return failing(func() error { return second(s.OpenFile(name, flag, 0)) })
	}

	// A directory opens to be listed, so what fails is using it as a file, unless opening does.
	using := func(use func(file afero.File) error) refusal {
		return failing(func() error {
			file, err := s.Open("reports")
			if err != nil {
				return err
			}
			defer file.Close()

			return use(file)
		})
	}

	s.keeps(map[string]refusal{
		"reading a directory":                   failing(func() error { return second(s.ReadFile("reports")) }),
		"creating a file over a directory":      failing(func() error { return second(s.Create("reports")) }),
		"opening a directory to write":          opening("reports", os.O_WRONLY),
		"opening a directory to read and write": opening("reports", os.O_RDWR),
		"opening a directory to append":         opening("reports", os.O_WRONLY|os.O_APPEND),
		"opening a directory to empty it":       opening("reports", os.O_WRONLY|os.O_TRUNC),
		"opening a directory to create it":      opening("reports", os.O_WRONLY|os.O_CREATE),
		"opening the root to write":             opening("/", os.O_RDWR),
		"removing a directory that isn't empty": failing(func() error { return s.Remove("reports") }),
		"copying a directory": using(func(file afero.File) error {
			return second(io.Copy(io.Discard, file))
		}),
		"copying to a directory": using(func(file afero.File) error {
			return second(io.Copy(file, &body{left: "x"}))
		}),
		"writing to a directory": using(func(file afero.File) error {
			return second(file.Write([]byte("x")))
		}),
		"reading a directory at an offset": using(func(file afero.File) error {
			_, err := file.ReadAt(make([]byte, 1), 0)

			if err == io.EOF { //nolint:errorlint // A file's end, which a directory hasn't.
				return nil
			}

			return err
		}),
		"cutting a directory short": using(func(file afero.File) error { return file.Truncate(0) }),
	})

	s.mkdir("empty")
	s.must("removing an empty directory", func() error { return s.Remove("empty") })
	require.Equal(s.t, []string{"reports"}, s.list("/"))
}

// treeIsRemoved checks that removing a tree removes all of it, and nothing else, nor what its name would match if it were a
// pattern.
func (s *subject) treeIsRemoved() {
	s.write("tmp/a/b/c.txt", "gamma")
	s.write("tmp/d.txt", "delta")
	s.write("tmp-2/e.txt", "epsilon")
	s.write("tmp.txt", "phi")

	before := s.tree()

	for _, name := range []string{"t_p", "t%p", "t*p", "t[m]p"} {
		s.write(name+"/own.txt", name)
		require.Equal(s.t, []string{"own.txt"}, s.list(name), "what's in %s, which would match tmp", name)

		s.must("renaming "+name, func() error { return s.Rename(name, "aside") })

		want := maps.Clone(before)
		want["aside"], want["aside/own.txt"] = aDirectory, name
		require.Equal(s.t, want, s.tree(), "renaming %s, which would match tmp", name)

		s.must("renaming it back", func() error { return s.Rename("aside", name) })
		s.must("removing "+name, func() error { return s.RemoveAll(name) })
		require.Equal(s.t, before, s.tree(), "removing %s, which would match tmp", name)
	}

	s.must("removing a tree", func() error { return s.RemoveAll("tmp") })
	s.must("removing a file as a tree", func() error { return s.RemoveAll("tmp.txt") })
	require.Equal(s.t, map[string]string{"tmp-2": aDirectory, "tmp-2/e.txt": "epsilon"}, s.tree())

	s.must("removing a file", func() error { return s.Remove("tmp-2/e.txt") })
	s.must("removing the directory it leaves empty", func() error { return s.Remove("tmp-2") })
	require.Empty(s.t, s.tree())
}

// againChangesNothing checks that removing what isn't there, and making a directory that is, succeed.
func (s *subject) againChangesNothing() {
	s.write(bFile, beta)
	s.write("c/d/e.txt", "epsilon")

	before := s.tree()

	for _, name := range []string{"never", "never/was", "c/never", "b.txt/under"} {
		for range 2 {
			s.must("removing everything under "+name, func() error { return s.RemoveAll(name) })
		}
	}

	for _, name := range []string{"c", "c/d", "/"} {
		s.must("making the directory "+name+", which is there", func() error { return s.MkdirAll(name, dirMode) })
	}

	require.Equal(s.t, before, s.tree())
}

// renamingMoves checks that a file renamed to a name that's free is there, with the mode it had, and no longer where it
// was, and that what's renamed to its own name stays, whether that fails or not.
func (s *subject) renamingMoves() {
	s.write(aFile, alpha)
	s.write("dir/b.txt", beta)

	s.must("renaming a file", func() error { return s.Rename(aFile, "dir/c.txt") })
	s.must("renaming another", func() error { return s.Rename("dir/b.txt", bFile) })

	moved := map[string]string{bFile: beta, aDir: aDirectory, "dir/c.txt": alpha}
	require.Equal(s.t, moved, s.tree())

	for _, name := range []string{bFile, "dir/c.txt", aDir} {
		if err := s.call(
			"renaming "+name+" to its own name",
			func() error { return s.Rename(name, name) },
		); err != nil {
			s.t.Logf("%s isn't renamed to its own name: %v", name, err)
			require.NotErrorIs(s.t, err, fs.ErrNotExist, "renaming %s, which is there, to its own name", name)
		}

		require.Equal(s.t, moved, s.tree(), "renaming %s to its own name lost something", name)
	}

	s.must("writing a file for its owner alone", func() error { return s.WriteFile("key", []byte(alpha), 0o600) })

	before := s.describe("key").Mode()

	s.must("renaming it", func() error { return s.Rename("key", "dir/key") })
	require.Equal(s.t, before, s.describe("dir/key").Mode(), "a file keeps its mode when it's renamed")
}

// replaces renames feed.json.new over feed.json, and returns false when that isn't supported.
func (s *subject) replaces() bool {
	s.t.Helper()

	return s.supports(replacing, func() error { return s.Rename("feed.json.new", "feed.json") })
}

// renamingReplaces checks that a file renamed over another takes its place, or that nothing changes where the storage has
// no way to.
func (s *subject) renamingReplaces() {
	s.write("feed.json", "old")
	s.must("writing a file for its owner alone", func() error {
		return s.WriteFile("feed.json.new", []byte("new"), 0o600)
	})

	before, mode := s.tree(), s.describe("feed.json.new").Mode()

	if s.replaces() {
		require.Equal(s.t, map[string]string{"feed.json": "new"}, s.tree())
		require.Equal(s.t, mode, s.describe("feed.json").Mode(), "a file keeps its mode when it replaces another")
	} else {
		require.Equal(s.t, before, s.tree(), "%s isn't supported, and changed the disk", replacing)
	}
}

// replacedUnderAReader checks that whoever reads a file as it's replaced gets all of the old contents or all of the new, and
// whoever asks whether it's there is told so.
func (s *subject) replacedUnderAReader() {
	const short = "a version that's quickly written"

	versions := []string{text(40_000), strings.ToUpper(text(50_000)), short}
	s.write("feed.json", versions[0])
	s.write("feed.json.new", versions[1])

	if !s.replaces() {
		return
	}

	all := make([]*looking, 0, lookers+1)

	for range lookers {
		all = append(all, s.whileReplacing(func() error { return second(s.Stat("feed.json")) }))
	}

	all = append(all, s.whileReplacing(func() error {
		got, err := s.ReadFile("feed.json")

		if err == nil && !slices.Contains(versions, string(got)) {
			return fmt.Errorf("a read got %d bytes that are none of the versions", len(got))
		}

		return err
	}))

	for i := range replacements {
		s.write("feed.json.new", versions[i%2])
		s.replaces()

		for _, l := range all {
			l.again()
		}
	}

	s.must(replacing+" again and again", func() error {
		for began := time.Now(); time.Since(began) < replacingFor; {
			if err := s.WriteFile("feed.json.new", []byte(short), fileMode); err != nil {
				return err
			}

			if err := s.Rename("feed.json.new", "feed.json"); err != nil {
				return err
			}
		}

		return nil
	})

	for _, l := range all {
		l.ends()
	}
}

// looking is a goroutine that looks at a file again and again while the suite replaces it.
type looking struct {
	s     *subject
	stop  context.CancelFunc
	done  chan error
	looks chan struct{}
}

// whileReplacing calls look again and again, until the looking it returns ends, look fails or the test is over.
func (s *subject) whileReplacing(look func() error) *looking {
	ctx, stop := context.WithCancel(s.t.Context())
	l := &looking{s: s, stop: stop, done: make(chan error, 1), looks: make(chan struct{})}

	go func() {
		defer close(l.looks)

		for ctx.Err() == nil {
			if err := look(); err != nil {
				l.done <- err

				return
			}

			select {
			case l.looks <- struct{}{}:
			default:
				runtime.Gosched() // Or nobody else gets on with it where there's one processor.
			}
		}

		l.done <- nil
	}()

	return l
}

// again waits until l has looked once more, or has failed.
func (l *looking) again() {
	l.s.t.Helper()
	l.s.must("looking at a file while it's replaced", func() error {
		<-l.looks

		return nil
	})
}

// ends stops l, and fails the test when what it saw was wrong.
func (l *looking) ends() {
	l.s.t.Helper()
	l.stop()
	l.s.must("looking at a file while it's replaced", func() error { return <-l.done })
}

// outlivesItsName checks that a file that's open still copies once another has taken its name.
func (s *subject) outlivesItsName() {
	old := text(100_000)
	s.write("feed.json", old)
	s.write("feed.json.new", "new")

	file := s.open("feed.json", os.O_RDONLY)

	if !s.replaces() {
		return
	}

	var got strings.Builder

	s.must("copying a file that was replaced while it's open", func() error {
		n, err := io.Copy(&got, file.File)

		return counted(n, err, len(old))
	})
	s.same(old, got.String(), "a file that was replaced while it's open")
	s.holds("feed.json", "new")
}

// renamingRefuses checks the renames that would lose something.
func (s *subject) renamingRefuses() {
	s.write(aFile, alpha)
	s.write("full/b.txt", beta)
	s.write("other/c.txt", "gamma")
	s.mkdir("empty")

	renaming := func(from, to string) refusal {
		return refusal{not: fs.ErrNotExist, call: func() error { return s.Rename(from, to) }}
	}

	s.keeps(map[string]refusal{
		"renaming a file over a directory":            renaming(aFile, "full"),
		"renaming a file over an empty directory":     renaming(aFile, "empty"),
		"renaming a directory over a file":            renaming("full", aFile),
		"renaming an empty directory over a file":     renaming("empty", aFile),
		"renaming a directory over one that's full":   renaming("other", "full"),
		"renaming an empty directory over a full one": renaming("empty", "full"),
		"renaming a directory into itself":            {call: func() error { return s.Rename("full", "full/within") }},
	})
}

// renamingMovesATree checks that a directory moves with everything in it, each with the mode it had, and what one renamed
// over an empty one leaves.
func (s *subject) renamingMovesATree() {
	s.mkdir("old")
	s.must("making a directory for its owner alone", func() error { return s.Mkdir("old/sub", 0o700) })
	s.must("writing a file for its owner alone", func() error {
		return s.WriteFile("old/sub/b.txt", []byte(beta), 0o600)
	})
	s.write("old/a.txt", alpha)
	s.write("old-2/c.txt", "gamma")
	s.mkdir("into")

	modes := func(tree string) map[string]os.FileMode {
		found := map[string]os.FileMode{}

		for _, name := range []string{"", "/a.txt", "/sub", "/sub/b.txt"} {
			found[name] = s.describe(tree + name).Mode()
		}

		return found
	}

	before := modes("old")

	s.must("renaming a directory", func() error { return s.Rename("old", "into/new") })
	require.Equal(s.t, before, modes("into/new"), "the modes in a directory that was renamed")

	moved := map[string]string{
		"into": aDirectory, "into/new": aDirectory, "into/new/a.txt": alpha, "into/new/sub": aDirectory,
		"into/new/sub/b.txt": beta, "old-2": aDirectory, "old-2/c.txt": "gamma",
	}
	require.Equal(s.t, moved, s.tree())

	s.mkdir("empty")

	moved["empty"] = aDirectory

	// Whether an empty directory is replaced depends on the driver, and either way nothing is lost.
	err := s.call("renaming a directory over an empty one", func() error { return s.Rename("old-2", "empty") })
	if err != nil {
		s.t.Logf("a directory isn't renamed over an empty one: %v", err)
	} else {
		delete(moved, "old-2")
		delete(moved, "old-2/c.txt")

		moved["empty/c.txt"] = "gamma"
	}

	require.Equal(s.t, moved, s.tree())
}

// safeForConcurrentUse checks that calls made at once don't get in each other's way.
func (s *subject) safeForConcurrentUse() {
	s.mkdir(aDir)

	errs := s.each("writing many files at once", writers, func(i int) error {
		name, contents := fmt.Sprintf("dir/%03d", i), strings.Repeat(fmt.Sprintf("%03d,", i), 100)

		if err := s.WriteFile(name, []byte(contents), fileMode); err != nil {
			return err
		}

		got, err := s.ReadFile(name)

		if err == nil && string(got) != contents {
			return fmt.Errorf("%s holds something else", name)
		}

		return err
	})
	require.NoError(s.t, errors.Join(errs...), "writing %d files at once, and reading each back", writers)
	require.Len(s.t, s.list(aDir), writers)

	for i := range replacements {
		name := fmt.Sprintf("trees/%d/a/b/c/d/e", i)
		made := s.each(
			"making one tree many times at once",
			callers,
			func(int) error { return s.MkdirAll(name, dirMode) },
		)
		require.NoError(s.t, errors.Join(made...), "nobody fails because another made a directory first")
	}

	contents := text(30) // iotest reads a byte at a time, and storage may serve one call at a time.
	s.write("shared", contents)

	errs = s.each("reading one file many times at once", callers, func(int) error {
		file, err := s.Open("shared")
		if err != nil {
			return err
		}
		defer file.Close()

		return iotest.TestReader(file, []byte(contents))
	})
	require.NoError(s.t, errors.Join(errs...), "one file opened %d times at once", callers)
}
