package filesystemtest

import (
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/spf13/afero"
)

// opening is a way of opening a file: how it's done, the flags it stands for, and what the output calls it.
type opening struct {
	what  string
	flags int
	open  func(name string) (afero.File, error)
}

// openings returns the ways of opening a file that are tried: each access with O_CREATE, O_CREATE and O_EXCL or neither, the
// two that write with O_TRUNC and O_APPEND too, and the two methods that take no flags.
func (s *subject) openings() []opening {
	type flag struct {
		bits int
		name string
	}

	ways := []opening{{"with Open", os.O_RDONLY, s.Open}, {"with Create", newFile, s.Create}}

	for _, access := range []flag{{os.O_RDONLY, "O_RDONLY"}, {os.O_WRONLY, "O_WRONLY"}, {os.O_RDWR, "O_RDWR"}} {
		for _, creating := range []flag{{}, {os.O_CREATE, "|O_CREATE"}, {os.O_CREATE | os.O_EXCL, "|O_CREATE|O_EXCL"}} {
			for _, writing := range []flag{
				{}, {os.O_TRUNC, "|O_TRUNC"}, {os.O_APPEND, "|O_APPEND"}, {os.O_TRUNC | os.O_APPEND, "|O_TRUNC|O_APPEND"},
			} {
				// What those two do to a file that's opened only to read is the system's to say.
				if access.bits == os.O_RDONLY && writing.bits != 0 {
					continue
				}

				flags := access.bits | creating.bits | writing.bits

				ways = append(ways, opening{
					what: "with " + access.name + creating.name + writing.name, flags: flags,
					open: func(name string) (afero.File, error) { return s.OpenFile(name, flags, fileMode) },
				})
			}
		}
	}

	return ways
}

// has reports whether the way has all of flags.
func (o opening) has(flags int) bool {
	return o.flags&flags == flags
}

// reads reports whether the way opens a file to read.
func (o opening) reads() bool {
	return !o.has(os.O_WRONLY)
}

// writes reports whether the way opens a file to write.
func (o opening) writes() bool {
	return o.has(os.O_WRONLY) || o.has(os.O_RDWR)
}

// opensAsFlagsSay checks each way of opening a file, for a name that's free and for a file that's there: whether it opens,
// what it holds then, and where what's written goes.
func (s *subject) opensAsFlagsSay() {
	appending := s.supports("appending", func() error { return s.appends("log", alpha) })

	s.must("removing the log", func() error { return s.RemoveAll("log") })

	for _, way := range s.openings() {
		if way.has(os.O_APPEND) && !appending {
			continue
		}

		open := func() error { return second(way.open(aFile)) }

		if free := "opening what isn't there " + way.what; way.has(os.O_CREATE) {
			s.isUsed(free, way, "")
		} else {
			s.keeps(map[string]refusal{free: {is: fs.ErrNotExist, call: open}})
		}

		s.write(aFile, alpha)

		taken := "opening a file that's there " + way.what

		switch {
		case way.has(os.O_EXCL):
			s.keeps(map[string]refusal{taken: {is: fs.ErrExist, call: open}})
			s.must("removing it", func() error { return s.Remove(aFile) })
		case way.has(os.O_TRUNC):
			// It's empty though nothing is written.
			s.openAs(taken, aFile, way.open).closes()
			s.same("", s.contents(aFile), taken+", and closing it")

			s.write(aFile, alpha)
			s.isUsed(taken, way, "")
		default:
			s.isUsed(taken, way, alpha)
		}
	}

	s.write(aFile, alpha)
	s.must("writing nothing over a file", func() error { return s.WriteFile(aFile, nil, fileMode) })
	s.holds(aFile, "")
}

// isUsed opens a.txt in the given way, which what says, and removes it in the end. It checks that the file holds holds,
// that each part that's written goes where the file is, or to its end when the way appends, and that it's all there, both
// through the file and once that's closed.
func (s *subject) isUsed(what string, way opening, holds string) {
	s.t.Helper()

	file, at := s.openAs(what, aFile, way.open), 0

	write := func(part string) {
		file.writes(part)

		if way.has(os.O_APPEND) {
			at = len(holds)
		}

		holds = holds[:at] + part + holds[min(at+len(part), len(holds)):]
	}

	if way.reads() && holds != "" {
		file.reads(holds[:2])

		at = 2
	}

	if way.writes() {
		write("XY")
		file.seeks(0)

		at = 0

		write("Z")
	}

	for how, read := range map[string]func(into *strings.Builder) error{
		"reading it": func(into *strings.Builder) error { return second(io.Copy(into, struct{ io.Reader }{file})) },
		"copying it": func(into *strings.Builder) error { return second(io.Copy(into, file.File)) },
	} {
		var got strings.Builder

		file.seeks(0)

		// One that was opened only to write refuses, which an end that comes at once doesn't.
		if !way.reads() {
			s.refuses(how+", "+what, refusal{not: io.EOF, call: func() error { return read(&got) }})

			continue
		}

		s.must(how+", "+what, func() error { return read(&got) })
		s.same(holds, got.String(), how+", "+what)
	}

	file.closes()
	s.same(holds, s.contents(aFile), what+", and closing it")
	s.must("removing it", func() error { return s.Remove(aFile) })
}
