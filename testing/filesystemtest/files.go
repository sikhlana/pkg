package filesystemtest

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	// pastTheEnd is what the output calls writing where a file has nothing yet, at an offset or after seeking there, where
	// that isn't supported.
	pastTheEnd = "writing past the end of a file"

	// cutting and extending are what it calls changing a file's length, to less and to more, where that isn't supported.
	cutting   = "cutting a file short"
	extending = "extending a file"
)

// errReader is the failure of a reader the suite writes a file from.
var errReader = errors.New("the suite's reader failed")

// readsAndSeeks checks an open file as testing/iotest does, and what a seek before its start does.
func (s *subject) readsAndSeeks() {
	contents := text(300)
	s.write(aFile, contents)

	file := s.open(aFile, os.O_RDONLY)
	s.must("reading and seeking in a file", func() error { return iotest.TestReader(file, []byte(contents)) })

	file.seeks(10)
	s.refuses("seeking before the start", refusal{
		call: func() error { return second(file.Seek(-1, io.SeekStart)) },
	})
	s.refuses("seeking before the start from the position", refusal{
		call: func() error { return second(file.Seek(-11, io.SeekCurrent)) },
	})
	s.refuses("seeking before the start from the end", refusal{
		call: func() error { return second(file.Seek(-301, io.SeekEnd)) },
	})
	s.refuses("reading at an offset before the start", refusal{
		not: io.EOF, call: func() error { return second(file.ReadAt(make([]byte, 1), -1)) },
	})
	file.readsAt(100, contents[100:120])
	file.reads(contents[10:15]) // A seek that failed leaves the position, and so does reading at an offset.

	// io.ReaderAt allows calls at once.
	s.race("reading one open file at many offsets at once", func(i, round int) error {
		at := (100*i + round) % 290
		got := make([]byte, 7)

		if n, err := file.ReadAt(got, int64(at)); string(got[:n]) != contents[at:at+7] {
			return errors.Join(fmt.Errorf("the %d bytes at %d are others: %q", n, at, got[:n]), err)
		}

		return nil
	})
	file.reads(contents[15:20])

	file.seeks(2000)
	file.ends()

	// Each opening has a position of its own.
	one, two := s.open(aFile, os.O_RDONLY), s.open(aFile, os.O_RDONLY)
	one.reads(contents[:5])
	two.reads(contents[:5])
	one.reads(contents[5:10])

	s.write("empty", "")
	s.open("empty", os.O_RDONLY).ends()

	large := text(1<<20 + 3)
	s.write("large", large)

	whole := s.open("large", os.O_RDONLY)
	whole.reads(large)
	whole.readsAt(0, large)
}

// writesWhereItIs checks that writing goes on from the file's position, which counts what was written, that much can be
// written at once, and that a file opened to read isn't written.
func (s *subject) writesWhereItIs() {
	s.write(aFile, "the old contents, which are longer")

	file := s.open(aFile, newFile)
	file.writes("alpha ")
	file.writes(beta)
	s.must("writing a string", func() error {
		n, err := file.WriteString(" gamma")

		return counted(int64(n), err, len(" gamma"))
	})

	file.isAt(io.SeekCurrent, 16)
	file.seeks(6)
	file.writes("BETA")
	file.reads(" gamma")
	file.writes("!")
	file.isAt(io.SeekEnd, 17)
	file.closes()
	s.holds(aFile, "alpha BETA gamma!")

	s.must("writing all of it", func() error { return s.WriteFile(aFile, []byte("short"), fileMode) })
	s.holds(aFile, "short")

	past := s.open(aFile, os.O_WRONLY)
	past.seeks(7)

	if s.supports(pastTheEnd, func() error {
		n, err := past.Write([]byte("end"))

		return counted(int64(n), err, 3)
	}) {
		past.closes()
		s.holds(aFile, "short\x00\x00end")
	}

	large := text(1<<20 + 3)

	s.must("writing much at once", func() error { return s.WriteFile("large", []byte(large), fileMode) })
	s.holds("large", large)

	s.refusesToBeWritten("Open", s.openAs("opening "+aFile, aFile, s.Open))
	s.refusesToBeWritten("OpenFile", s.open(aFile, os.O_RDONLY))
}

// refusesToBeWritten checks that no way of writing to file, which was opened only to read by the method named how, does
// anything or says that it did.
func (s *subject) refusesToBeWritten(how string, file *opened) {
	s.t.Helper()
	s.keeps(map[string]refusal{
		"writing to a file opened to read with " + how: {
			call: func() error { return second(file.Write([]byte("x"))) },
		},
		"writing a string to a file opened to read with " + how: {
			call: func() error { return second(file.WriteString("x")) },
		},
		"writing at an offset to a file opened to read with " + how: {
			call: func() error { return second(file.WriteAt([]byte("x"), 0)) },
		},
		"copying to a file opened to read with " + how: {
			call: func() error { return second(io.Copy(file.File, &body{left: "x"})) },
		},
	})
}

// writesAtOffsets checks writing at an offset, which not every storage can do.
func (s *subject) writesAtOffsets() {
	s.write(aFile, "0123456789")

	file := s.open(aFile, os.O_RDWR)

	writeAt := func(part string, off int64) func() error {
		return func() error {
			n, err := file.WriteAt([]byte(part), off)

			return counted(int64(n), err, len(part))
		}
	}

	if !s.supports("writing at an offset", writeAt("abc", 4)) {
		return
	}

	want := "XY23abc789"

	file.writes("XY") // The position is where it was.
	file.readsAt(0, want)
	s.refuses("writing at an offset before the start", refusal{call: writeAt("x", -1)})

	if s.supports(pastTheEnd, writeAt("89ab", 8)) {
		want = want[:8] + "89ab"

		if s.supports(pastTheEnd, writeAt("end", 14)) {
			want += "\x00\x00end"
		}
	}

	file.closes()
	s.holds(aFile, want)

	s.write(bFile, "0123456789")

	file = s.open(bFile, os.O_WRONLY)
	s.must("writing at an offset to a file opened only to write", writeAt("abc", 4))
	file.closes()
	s.holds(bFile, "0123abc789")

	large := text(1<<20 + 3)
	s.write("large", strings.ToUpper(large))

	whole := s.open("large", os.O_RDWR)

	s.must("writing much at once at an offset", func() error {
		n, err := whole.WriteAt([]byte(large), 0)

		return counted(int64(n), err, len(large))
	})
	whole.closes()
	s.holds("large", large)

	// io.WriterAt allows calls at once, for parts that don't overlap.
	parts := text(3 * racers * rounds)
	written := []byte(strings.ToUpper(parts))
	s.write("parts", string(written))

	shared := s.open("parts", os.O_RDWR)
	done := s.race("writing one open file at many offsets at once", func(i, round int) error {
		at := 3 * (round*racers + i)
		n, err := shared.WriteAt([]byte(parts[at:at+3]), int64(at))

		return counted(int64(n), err, 3)
	})

	shared.closes()

	for i, times := range done {
		for round := range times {
			at := 3 * (round*racers + i)
			copy(written[at:], parts[at:at+3])
		}
	}

	s.holds("parts", string(written))
}

// race calls fn from racers at once, each with its number and how often it has called it, again and again for a moment, and
// returns how often each did. It fails the test, naming what, unless every call returns no error.
func (s *subject) race(what string, fn func(racer, round int) error) []int {
	s.t.Helper()

	done := make([]int, racers)
	began := time.Now()

	errs := s.each(what, racers, func(i int) error {
		for round := range rounds {
			if round >= leastRounds && time.Since(began) > sharingFor {
				return nil
			}

			if err := fn(i, round); err != nil {
				return err
			}

			done[i]++
		}

		return nil
	})
	require.NoError(s.t, errors.Join(errs...), what)

	return done
}

// truncates checks cutting a file short and extending one, each of which not every storage can do. The position stays.
func (s *subject) truncates() {
	const held = "012345"

	for _, tc := range []struct {
		what     string
		flag     int
		at, size int64
		want     string
	}{
		{cutting, os.O_RDWR, 2, 4, "01XY"},
		{cutting, os.O_WRONLY, 2, 4, "01XY"},
		{cutting, os.O_RDWR, 0, 0, "XY"},
		{extending, os.O_RDWR, 2, 8, "01XY45\x00\x00"},
		{extending, os.O_WRONLY, 2, 8, "01XY45\x00\x00"},
	} {
		s.write(aFile, held)

		file := s.open(aFile, tc.flag)
		file.seeks(tc.at)

		want := held

		if s.supports(tc.what, func() error { return file.Truncate(tc.size) }) {
			file.writes("XY")

			want = tc.want
		}

		file.closes()
		s.holds(aFile, want)
	}

	s.write(aFile, held)

	file := s.open(aFile, os.O_RDWR)
	s.keeps(map[string]refusal{
		"cutting a file to less than nothing": {call: func() error { return file.Truncate(-1) }},
	})

	// What was cut doesn't come back.
	s.write(bFile, held)

	again := s.open(bFile, os.O_RDWR)

	if s.supports(cutting, func() error { return again.Truncate(2) }) &&
		s.supports(extending, func() error { return again.Truncate(6) }) {
		again.closes()
		s.holds(bFile, "01\x00\x00\x00\x00")
	}

	// Whether a file that was opened to read can be cut is the driver's to say, and once it says so it's cut.
	toRead, want := s.open(aFile, os.O_RDONLY), held

	if s.call("cutting a file opened to read", func() error { return toRead.Truncate(0) }) == nil {
		want = ""
	}

	toRead.closes()
	s.holds(aFile, want)
}

// syncs checks that what's written is there once a file is synced, which not every storage can do.
func (s *subject) syncs() {
	file := s.open(aFile, newFile)
	file.writes(alpha)

	s.supports("syncing", file.Sync)
	file.closes()
	s.holds(aFile, alpha)
}

// copiesBetweenDisks checks that io.Copy takes a file to another disk and back, whatever quicker ways of copying it has,
// and that a copy starts from the file's position and leaves it at what was copied.
func (s *subject) copiesBetweenDisks() {
	contents := text(1<<20 + 3)

	up := s.open("up", newFile)
	up.copiesFrom(&body{left: contents}, len(contents))
	up.closes()
	s.holds("up", contents)

	other := s.another()

	from, down := s.open("up", os.O_RDONLY), other.open("down", newFile)
	down.copiesFrom(from.File, len(contents))
	down.closes()
	other.holds("down", contents)

	again := s.open("again", newFile)
	again.copiesFrom(other.open("down", os.O_RDONLY).File, len(contents))
	again.closes()
	s.holds("again", contents)

	var tail strings.Builder

	from.seeks(1 << 20)
	s.must("copying the rest of a file", func() error {
		n, err := io.Copy(&tail, from.File)

		return counted(n, err, 3)
	})
	s.same(contents[1<<20:], tail.String(), "the rest of a file")
	from.ends()

	s.write("up", "head ")

	rest := s.open("up", os.O_RDWR)
	rest.seeks(5)
	rest.copiesFrom(&body{left: alpha}, 5)
	rest.writes(" beta")
	rest.closes()
	s.holds("up", "head alpha beta")
}

// appendingNeverOverwrites checks that a write to a file opened for appending goes to its end, which not every storage
// can do.
func (s *subject) appendingNeverOverwrites() {
	s.write("log", "first,")

	if !s.supports("appending", func() error { return s.appends("log", "zero,") }) {
		return
	}

	// Both are open before either writes, and the first is closed before the second does, since what's written may only be
	// there then.
	one, two := s.open("log", os.O_WRONLY|os.O_APPEND), s.open("log", os.O_WRONLY|os.O_APPEND)
	one.writes("one,")
	one.copiesFrom(&body{left: "two,"}, 4)
	one.seeks(0) // Where the file is doesn't matter.
	one.writes("three,")
	one.closes()

	two.writes("four,")
	two.copiesFrom(&body{left: "five,"}, 5)
	s.must("writing a string to the end", func() error {
		n, err := two.WriteString("six,")

		return counted(int64(n), err, 4)
	})
	two.closes()

	want := "first,zero,one,two,three,four,five,six,"
	s.holds("log", want)

	// An offset is for the driver to refuse, or to ignore, and then the write goes to the end like any other.
	again := s.open("log", os.O_WRONLY|os.O_APPEND)
	err := s.call("writing at an offset to a file opened for appending", func() error {
		n, err := again.WriteAt([]byte("seven"), 0)

		return counted(int64(n), err, len("seven"))
	})

	require.NotErrorIs(s.t, err, errMiscounted, "writing at an offset to a file opened for appending")

	if err == nil {
		want += "seven"
	} else {
		s.t.Logf("a file opened for appending takes no offset: %v", err)
	}

	again.closes()
	s.holds("log", want)

	s.must("appending to a new file", func() error { return s.appends("new", "x") })
	s.holds("new", "x")
}

// appends writes part to the named file, which it opens for appending, or creates.
func (s *subject) appends(name, part string) error {
	file, err := s.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_APPEND, fileMode)
	if err != nil {
		return err
	}

	n, err := file.Write([]byte(part))

	return errors.Join(counted(int64(n), err, len(part)), file.Close())
}

// failedWriteIsReported checks that writing from a reader reports what went wrong.
func (s *subject) failedWriteIsReported() {
	s.write("taken/a.txt", alpha)

	s.keeps(map[string]refusal{
		"writing over a directory from a reader": {
			call: func() error { return s.WriteReader("taken", &body{left: "x"}) },
		},
		"writing a new file over a directory": {
			is: fs.ErrExist, call: func() error { return s.SafeWriteReader("taken", &body{left: "x"}) },
		},
		"writing over a directory": {
			call: func() error { return s.WriteFile("taken", []byte("x"), fileMode) },
		},
	})

	for i, write := range []func(name string, r io.Reader) error{s.WriteReader, s.SafeWriteReader} {
		s.refuses("writing from a reader that fails", refusal{is: errReader, call: func() error {
			return write(fmt.Sprintf("%d.txt", i), &body{left: beta, err: errReader})
		}})
	}
}
