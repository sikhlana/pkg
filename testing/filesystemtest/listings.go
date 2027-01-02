package filesystemtest

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
)

// listingsAreWhole checks that a listing has everything in it, sorted, and that one read in parts ends.
func (s *subject) listingsAreWhole() {
	want := make([]string, 0, 12)

	for i := range 11 {
		want = append(want, fmt.Sprintf("%02d.txt", i))
	}

	for _, name := range slices.Backward(want) {
		s.write("dir/"+name, name)
	}

	s.write("dir/sub/nested.txt", "nested")

	want = append(want, "sub")

	require.Equal(s.t, want, s.list(aDir))
	require.Equal(s.t, []string{aDir}, s.list("/"))

	s.mkdir("empty")
	require.Empty(s.t, s.list("empty"))

	for _, how := range []string{"ReadDir", "Readdir", "Readdirnames"} {
		for _, some := range []int{1, 5} {
			require.Equal(s.t, want, s.open(aDir, os.O_RDONLY).inParts(how, some, len(want)), "%s(%d)", how, some)
			require.Empty(s.t, s.open("empty", os.O_RDONLY).inParts(how, some, 0), "%s(%d) of nothing", how, some)
		}

		// Any other number asks for all that's left, which at the end is nothing, and no error.
		for _, all := range []int{0, -1} {
			dir := s.open(aDir, os.O_RDONLY)
			require.Equal(s.t, want, dir.allThatsLeft(how, all), "%s(%d)", how, all)
			require.Empty(s.t, dir.allThatsLeft(how, all), "%s(%d) at the end", how, all)

			begun := s.open(aDir, os.O_RDONLY)

			var first []string

			s.must("listing the first of a directory", func() error {
				var err error

				first, err = begun.listings()[how](1)

				return err
			})
			require.ElementsMatch(
				s.t,
				want,
				slices.Concat(first, begun.allThatsLeft(how, all)),
				"%s(1), and then %[1]s(%d)",
				how,
				all,
			)
			require.Empty(s.t, s.open("empty", os.O_RDONLY).allThatsLeft(how, all), "%s(%d) of nothing", how, all)
		}
	}
}

// listings returns each way an open directory has of listing some of what's in it, by its method's name.
func (o *opened) listings() map[string]func(n int) ([]string, error) {
	return map[string]func(n int) ([]string, error){
		"Readdirnames": func(n int) ([]string, error) { return o.Readdirnames(n) },
		"Readdir": func(n int) ([]string, error) {
			infos, err := o.Readdir(n)

			return namesOf(infos), err
		},
		// afero.NewIOFS lists with it, when the driver's file has it.
		"ReadDir": func(n int) ([]string, error) {
			dir, ok := o.File.(fs.ReadDirFile)

			if !ok {
				return nil, fmt.Errorf("%T has no ReadDir, which the suite's own files have", o.File)
			}

			entries, err := dir.ReadDir(n)
			names := make([]string, 0, len(entries))

			for _, entry := range entries {
				names = append(names, entry.Name())
			}

			return names, err
		},
	}
}

// allThatsLeft returns, sorted, what the listing how gives when it's asked for n, which isn't a number of entries.
func (o *opened) allThatsLeft(how string, n int) []string {
	o.s.t.Helper()

	var found []string

	o.s.must(fmt.Sprintf("listing %s with %s(%d)", o.name, how, n), func() error {
		var err error

		found, err = o.listings()[how](n)

		return err
	})
	slices.Sort(found)

	return found
}

// holdsMany checks that a directory with many files in it is listed, read in parts, renamed and removed like any other. Any of
// those may take as long as a step, since it can take longer the more there is.
func (s *subject) holdsMany() {
	s.mkdir(aDir)

	want := make([]string, many)

	for i := range want {
		want[i] = fmt.Sprintf("%04d.txt", i)
	}

	// A step for each hundred, since storage may serve one call at a time.
	for some := range slices.Chunk(want, 100) {
		errs := s.each("writing many files", len(some), func(i int) error {
			return s.WriteFile("dir/"+some[i], nil, fileMode)
		})
		require.NoError(s.t, errors.Join(errs...), "writing %d files", many)
	}

	s.driver.w.takesLong(true)
	defer s.driver.w.takesLong(false)

	// Names that are as many make one text, since a difference is then told in a line.
	all := strings.Join(want, "\n")

	s.same(all, strings.Join(s.list(aDir), "\n"), fmt.Sprintf("a listing of %d files", many))
	s.same(all, strings.Join(s.open(aDir, os.O_RDONLY).inParts("Readdirnames", 400, many), "\n"),
		fmt.Sprintf("a listing of %d files, in parts", many))

	s.must("renaming a directory with many files", func() error { return s.Rename(aDir, "moved") })
	require.Equal(s.t, []string{"moved"}, s.list("/"))
	s.same(all, strings.Join(s.list("moved"), "\n"), fmt.Sprintf("a renamed directory of %d files", many))

	s.must("removing a directory with many files", func() error { return s.RemoveAll("moved") })
	require.Empty(s.t, s.tree(), "how much removing a tree of %d files left", many)
}

// inParts returns, sorted, what the listing how gives, part at a time, until it gives io.EOF, failing the test once it
// gives more than that, or more than the most there are.
func (o *opened) inParts(how string, part, most int) []string {
	o.s.t.Helper()

	next := o.listings()[how]

	var found []string

	for {
		var (
			some []string
			err  error
		)

		o.s.must("listing a part of "+o.name, func() error {
			some, err = next(part)

			return nil
		})

		if err == io.EOF { //nolint:errorlint // A listing ends with io.EOF itself.
			require.Empty(
				o.s.t,
				some,
				"a listing's last entries come with io.EOF, where whoever stops at it misses them",
			)
			slices.Sort(found)

			return found
		}

		require.NoError(o.s.t, err, "listing a part of %s", o.name)
		require.NotEmpty(o.s.t, some, "a part of a listing is empty, and isn't its end")
		require.LessOrEqual(o.s.t, len(some), part, "a part of a listing has more than was asked for")

		found = append(found, some...)
		require.LessOrEqual(o.s.t, len(found), most, "a listing gives more than there is, and may never end")
	}
}

// patternsFindNames checks that what a listing gives can be matched.
func (s *subject) patternsFindNames() {
	const one, other = "inbox/a.csv", "inbox/b.csv"

	for _, name := range []string{other, one, "inbox/a.txt", "2027/01/a.csv", "top.csv"} {
		s.write(name, "x")
	}

	patterns := map[string][]string{
		"inbox/*.csv":   {one, other},
		"*/a.csv":       {one},
		"*/01/a.csv":    {"2027/01/a.csv"},
		one:             {one},
		"outbox/*.csv":  nil,
		"top.csv/*.csv": nil,
	}

	for _, pattern := range slices.Sorted(maps.Keys(patterns)) {
		var got []string

		s.must("matching "+pattern, func() error {
			var err error

			got, err = s.Glob(pattern)

			return err
		})
		require.Equal(s.t, patterns[pattern], got, pattern)
	}
}

// facts are what's known of a file or a directory.
type facts struct {
	name    string
	size    int64
	mode    os.FileMode
	isDir   bool
	changed time.Time
}

// factsOf returns what info says now.
func factsOf(info os.FileInfo) facts {
	return facts{
		name:    info.Name(),
		size:    info.Size(),
		mode:    info.Mode(),
		isDir:   info.IsDir(),
		changed: info.ModTime().Round(0).UTC(),
	}
}

// knownAlike checks that Stat and a listing say the same of each of names, which are all there is in the named directory.
func (s *subject) knownAlike(dir string, names ...string) {
	s.t.Helper()

	infos := s.listed(dir)
	require.Equal(s.t, names, namesOf(infos))

	for _, info := range infos {
		require.Equal(
			s.t,
			factsOf(s.describe(dir+"/"+info.Name())),
			factsOf(info),
			"what Stat says of %s, and a listing",
			info.Name(),
		)
	}
}

// knownAsItWas checks that what was told of a file, in each of the ways there are, is the same and doesn't change with it.
func (s *subject) knownAsItWas() {
	s.write("inbox/a.txt", alpha)
	s.mkdir("inbox/sub")
	s.knownAlike("inbox", aFile, "sub")

	file := s.open("inbox/a.txt", os.O_RDONLY)

	// Whether an open file's own word follows what's written by another is the driver's to say, so it's only kept.
	const open = "describing it, open"

	told := map[string]func() (os.FileInfo, error){
		"describing it": func() (os.FileInfo, error) { return s.Stat("inbox/a.txt") },
		"describing it as a link": func() (os.FileInfo, error) {
			info, _, err := s.LstatIfPossible("inbox/a.txt")

			return info, err
		},
		open: file.Stat,
		"listing its directory": func() (os.FileInfo, error) {
			infos, err := s.ReadDir("inbox")

			if err != nil || len(infos) != 2 {
				return nil, fmt.Errorf("a listing of %d: %w", len(infos), err)
			}

			return infos[0], nil
		},
	}

	tell := func(what string, size int64) os.FileInfo {
		var info os.FileInfo

		s.must(what, func() error {
			var err error

			info, err = told[what]()

			return err
		})
		require.Equal(s.t, size, info.Size(), "the size from %s", what)

		return info
	}

	ways := slices.Sorted(maps.Keys(told))
	infos, before := make([]os.FileInfo, 0, len(ways)), make([]facts, 0, len(ways))

	for _, what := range ways {
		info := tell(what, 5)
		infos, before = append(infos, info), append(before, factsOf(info))

		require.Equal(s.t, aFile, info.Name(), "the name from %s", what)
	}

	s.write("inbox/a.txt", "alpha and more")
	s.supports("changing modes", func() error { return s.Chmod("inbox/a.txt", 0o600) })
	s.supports("changing times", func() error { return s.Chtimes("inbox/a.txt", longAgo(), longAgo()) })
	s.supports("changing a directory's mode", func() error { return s.Chmod("inbox/sub", 0o700) })
	s.supports("changing a directory's times", func() error { return s.Chtimes("inbox/sub", longAgo(), longAgo()) })
	s.knownAlike("inbox", aFile, "sub")

	for i, what := range ways {
		require.Equal(s.t, before[i], factsOf(infos[i]), "what %s said, kept from before the file changed", what)

		if what != open {
			tell(what, 14)
		}
	}
}

// walked returns the names a walk of name visits, in order, both ways of walking having to agree. A link has " (link)"
// after it.
func (s *subject) walked(name string) []string {
	s.t.Helper()

	var (
		walked, dirWalked   []string
		visited, dirVisited visits
	)

	marked := func(name string, mode os.FileMode) string {
		if mode&fs.ModeSymlink != 0 {
			return name + " (link)"
		}

		return name
	}

	s.must("walking "+name, func() error {
		return errors.Join(
			s.Walk(name, func(name string, info os.FileInfo, err error) error {
				if err != nil {
					return err
				}

				walked = append(walked, marked(name, info.Mode()))

				return visited.another()
			}),
			s.WalkDir(name, func(name string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}

				dirWalked = append(dirWalked, marked(name, entry.Type()))

				return dirVisited.another()
			}),
		)
	})
	require.Equal(s.t, walked, dirWalked, "both ways of walking visit the same")

	return walked
}

// walksInOrder checks that a walk visits everything once, in name order.
func (s *subject) walksInOrder() {
	for _, name := range []string{"b/2.txt", "b/1.txt", aFile, "b/c/3.txt", "b-2"} {
		s.write(name, "x")
	}

	tree := []string{"b", "b/1.txt", "b/2.txt", "b/c", "b/c/3.txt"}

	require.Equal(s.t, tree, s.walked("b"))
	require.Equal(s.t, slices.Concat([]string{".", aFile}, tree, []string{"b-2"}), s.walked("."))
}

// linksAreNotFollowed checks that walking and removing a tree take a symbolic link as itself, where one can be made.
func (s *subject) linksAreNotFollowed() {
	linker, ok := s.driver.files.(afero.Linker)

	if !ok {
		s.t.Skip("links weren't checked: the driver's filesystem isn't an afero.Linker, which makes them")
	}

	s.write("kept/a.txt", alpha)
	s.mkdir(aDir)

	links := map[string]string{
		"dir/again": "../dir",
		"dir/gone":  "../nowhere",
		"dir/other": "../kept",
		"file":      "kept/a.txt",
		"kept too":  "kept",
	}

	for _, name := range slices.Sorted(maps.Keys(links)) {
		what := "linking " + name + " to " + links[name]
		err := s.call(what, func() error {
			return s.driver.w.run("SymlinkIfPossible of "+name, func() error {
				return linker.SymlinkIfPossible(links[name], name)
			})
		})

		// Some of afero's own are Linkers whatever they're over.
		if errors.Is(err, afero.ErrNoSymlink) || errors.Is(err, errors.ErrUnsupported) {
			s.t.Skipf("links weren't checked: the driver's filesystem can't make one: %v", err)
		}

		require.NoError(s.t, err, what)
	}

	require.Equal(s.t, []string{aDir, "dir/again (link)", "dir/gone (link)", "dir/other (link)"}, s.walked(aDir))

	s.must("removing a link as a tree", func() error { return s.RemoveAll("dir/other") })
	s.must("removing a tree with a link in it", func() error { return s.RemoveAll(aDir) })
	s.must("removing a link to a file", func() error { return s.Remove("file") })
	s.must("removing a link to a directory that holds something", func() error { return s.Remove("kept too") })
	require.Equal(s.t, map[string]string{"kept": aDirectory, "kept/a.txt": alpha}, s.tree(),
		"what a link leads to is never removed with it")
}
