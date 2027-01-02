package filesystemtest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// errWriter is the failure of a writer the suite copies a file to.
var errWriter = errors.New("the suite's writer failed")

// source is what the functions of io read from: a disk's file, and the same bytes in memory.
type source interface {
	io.ReadSeeker
	io.ReaderAt
}

// target is what they write to: a disk's file, and a [sink].
type target interface {
	io.Writer
	io.WriterAt
}

// outcome is what a use of one of io's functions came to: the bytes that got through, the number it reported and its
// error.
type outcome struct {
	bytes string
	n     int64
	err   error
}

// alike reports whether err is want. Callers compare the errors io returns with ==, so only one of the suite's own may be
// wrapped on its way.
func (o outcome) alike(want error) bool {
	if want == errReader || want == errWriter { //nolint:errorlint // They're compared as they are, not what they wrap.
		return errors.Is(o.err, want)
	}

	return o.err == want //nolint:errorlint // As above.
}

// reading is a use of one of io's functions that reads from a source.
type reading struct {
	name string
	use  func(from source) outcome
}

// writing is a use of one of io's functions that writes to a target.
type writing struct {
	name string
	use  func(to target) (int64, error)

	// atOffset is whether it writes at an offset, which not every storage can do.
	atOffset bool
}

// readings returns every function of io that takes a reader, and every reader it makes around one, over a source of size
// bytes, among them uses that reach its end and ones whose other side fails.
func readings(size int) []reading {
	return append(copyReadings(size), readerReadings(size)...)
}

// copyReadings returns the uses of io's functions that copy from a reader.
func copyReadings(size int) []reading {
	// into returns the outcome of copying to a buffer.
	into := func(copies func(to *bytes.Buffer) (int64, error)) outcome {
		var b bytes.Buffer

		n, err := copies(&b)

		return outcome{bytes: b.String(), n: n, err: err}
	}

	return []reading{
		{"Copy", func(from source) outcome {
			return into(func(to *bytes.Buffer) (int64, error) { return io.Copy(to, from) })
		}},
		{"Copy to a writer with no quicker way", func(from source) outcome {
			return into(func(to *bytes.Buffer) (int64, error) { return io.Copy(struct{ io.Writer }{to}, from) })
		}},
		{"Copy to a writer that fails", func(from source) outcome {
			to := &failing{takes: 1000}
			n, err := io.Copy(to, from)

			return outcome{bytes: to.took.String(), n: n, err: err}
		}},
		{"Copy to Discard", func(from source) outcome {
			n, err := io.Copy(io.Discard, from)

			return outcome{n: n, err: err}
		}},
		{"CopyN", func(from source) outcome {
			return into(func(to *bytes.Buffer) (int64, error) { return io.CopyN(to, from, int64(size/2)) })
		}},
		{"CopyN of more than there is", func(from source) outcome {
			return into(func(to *bytes.Buffer) (int64, error) { return io.CopyN(to, from, int64(size)+1) })
		}},
		{"CopyBuffer", func(from source) outcome {
			return into(func(to *bytes.Buffer) (int64, error) { return io.CopyBuffer(to, from, make([]byte, 1000)) })
		}},
		{"CopyBuffer with no quicker way", func(from source) outcome {
			return into(func(to *bytes.Buffer) (int64, error) {
				return io.CopyBuffer(struct{ io.Writer }{to}, struct{ io.Reader }{from}, make([]byte, 1000))
			})
		}},
		{"MultiWriter", func(from source) outcome {
			return into(func(to *bytes.Buffer) (int64, error) { return io.Copy(io.MultiWriter(to, io.Discard), from) })
		}},
		{"Pipe", func(from source) outcome {
			r, w := io.Pipe()
			defer r.Close()

			go func() { w.CloseWithError(second(io.Copy(w, from))) }()

			return all(r)
		}},
	}
}

// readerReadings returns the uses of io's functions that read from a reader, and of the readers io makes around one.
func readerReadings(size int) []reading {
	// full returns the outcome of reading into a buffer of n bytes.
	full := func(n int, read func(b []byte) (int, error)) outcome {
		b := make([]byte, n)
		got, err := read(b)

		return outcome{bytes: string(b[:got]), n: int64(got), err: err}
	}

	return []reading{
		{"ReadAll", func(from source) outcome { return all(from) }},
		{"ReadFull", func(from source) outcome {
			return full(99, func(b []byte) (int, error) { return io.ReadFull(from, b) })
		}},
		{"ReadFull of more than there is", func(from source) outcome {
			return full(size+1, func(b []byte) (int, error) { return io.ReadFull(from, b) })
		}},
		{"ReadAtLeast", func(from source) outcome {
			return full(99, func(b []byte) (int, error) { return io.ReadAtLeast(from, b, 99) })
		}},
		{"ReadAtLeast into too little", func(from source) outcome {
			return full(99, func(b []byte) (int, error) { return io.ReadAtLeast(from, b, 100) })
		}},
		{"LimitReader", func(from source) outcome { return all(io.LimitReader(from, 99)) }},
		{"LimitReader of more than there is", func(from source) outcome {
			return all(io.LimitReader(from, int64(size)+1))
		}},
		{"TeeReader", func(from source) outcome {
			var b bytes.Buffer

			read := all(io.TeeReader(from, &b))
			read.bytes += b.String()

			return read
		}},
		{"MultiReader", func(from source) outcome {
			return all(io.MultiReader(strings.NewReader("before "), from, strings.NewReader(" after")))
		}},
		{"NopCloser", func(from source) outcome { return all(io.NopCloser(from)) }},
		{"NewSectionReader", func(from source) outcome { return all(io.NewSectionReader(from, 100, 50)) }},
		{"NewSectionReader past the end", func(from source) outcome {
			return all(io.NewSectionReader(from, int64(size)-10, 50))
		}},
		{"NewSectionReader, seeking and at an offset", func(from source) outcome {
			section := io.NewSectionReader(from, 100, 50)

			if _, err := section.Seek(-20, io.SeekEnd); err != nil {
				return outcome{err: err}
			}

			at := full(30, func(b []byte) (int, error) { return section.ReadAt(b, 30) })
			rest := all(section)

			if rest.err != nil {
				return rest
			}

			return outcome{bytes: at.bytes + rest.bytes, n: at.n + rest.n, err: at.err}
		}},
	}
}

// writings returns every function of io that takes a writer, and every writer it makes around one, writing contents or
// less, among them ones whose reader ends early or fails.
func writings(contents string) []writing {
	size := int64(len(contents))

	return []writing{
		{name: "Copy", use: func(to target) (int64, error) { return io.Copy(to, &body{left: contents}) }},
		{name: "Copy from a reader with a quicker way", use: func(to target) (int64, error) {
			return io.Copy(to, strings.NewReader(contents))
		}},
		{name: "Copy from a reader that fails", use: func(to target) (int64, error) {
			return io.Copy(to, &body{left: contents, err: errReader})
		}},
		{name: "CopyN", use: func(to target) (int64, error) { return io.CopyN(to, &body{left: contents}, size/2) }},
		{name: "CopyN of more than there is", use: func(to target) (int64, error) {
			return io.CopyN(to, &body{left: contents}, size+1)
		}},
		{name: "CopyBuffer", use: func(to target) (int64, error) {
			return io.CopyBuffer(to, &body{left: contents}, make([]byte, 1000))
		}},
		{name: "CopyBuffer with no quicker way", use: func(to target) (int64, error) {
			return io.CopyBuffer(struct{ io.Writer }{to}, &body{left: contents}, make([]byte, 1000))
		}},
		{name: "WriteString", use: func(to target) (int64, error) {
			n, err := io.WriteString(to, contents)

			return int64(n), err
		}},
		{name: "MultiWriter", use: func(to target) (int64, error) {
			return io.Copy(io.MultiWriter(io.Discard, to), &body{left: contents})
		}},
		{name: "TeeReader", use: func(to target) (int64, error) {
			return io.Copy(io.Discard, io.TeeReader(&body{left: contents}, to))
		}},
		{name: "Pipe", use: func(to target) (int64, error) {
			r, w := io.Pipe()
			defer r.Close() // A target that failed leaves the pipe unread, and whoever writes to it waiting.

			go func() { w.CloseWithError(second(io.WriteString(w, contents))) }()

			return io.Copy(to, r)
		}},
		{name: "NewOffsetWriter", atOffset: true, use: func(to target) (int64, error) {
			return io.Copy(io.NewOffsetWriter(to, 3), &body{left: contents})
		}},
		{name: "NewOffsetWriter, seeking and at an offset", atOffset: true, use: func(to target) (int64, error) {
			w := io.NewOffsetWriter(to, 3)

			if _, err := w.Seek(5, io.SeekStart); err != nil {
				return 0, err
			}

			n, err := io.WriteString(w, alpha)
			at, atErr := w.WriteAt([]byte(beta), 20)

			return int64(n + at), errors.Join(err, atErr)
		}},
	}
}

// worksWithIO checks that every function of io does with a disk's file what it does with the same bytes in memory: gets
// the same ones through, reports the same number, returns the same error, and leaves the same to read.
func (s *subject) worksWithIO() {
	contents := text(128<<10 + 5)
	s.write("in", contents)

	for _, r := range readings(len(contents)) {
		for _, start := range []int64{0, 100} {
			what := fmt.Sprintf("io.%s, from %d", r.name, start)
			memory, file := strings.NewReader(contents), s.open("in", os.O_RDONLY)

			want, wantRest := r.after(start, memory)

			var got, rest outcome

			s.must(what, func() error {
				got, rest = r.after(start, file.File)

				return nil
			})

			s.sameOutcome(what, want, got)

			// How far a file was read before the writer failed depends on how much is read at a time.
			if !errors.Is(want.err, errWriter) {
				s.sameOutcome(what+", and reading on", wantRest, rest)
			}

			file.closes()
		}
	}

	for i, w := range writings(contents) {
		what := "io." + w.name + " to a file"
		memory, file := &sink{}, s.open(fmt.Sprintf("out-%d", i), newFile)

		n, err := w.use(memory)
		want := outcome{bytes: memory.String(), n: n, err: err}

		var got outcome

		use := func() error {
			got.n, got.err = w.use(file.File)

			if w.atOffset && errors.Is(got.err, errors.ErrUnsupported) {
				return got.err
			}

			return nil
		}

		if !s.supports(what, use) {
			continue
		}

		file.closes()

		got.bytes = s.contents(file.name)
		s.sameOutcome(what, want, got)
	}
}

// after returns what r comes to from start, and what reading on gives then.
func (r reading) after(start int64, from source) (outcome, outcome) {
	if _, err := from.Seek(start, io.SeekStart); err != nil {
		return outcome{err: err}, outcome{}
	}

	return r.use(from), all(from)
}

// sameOutcome fails the test, naming what, unless got is want.
func (s *subject) sameOutcome(what string, want, got outcome) {
	s.t.Helper()

	if !got.alike(want.err) {
		s.failf(what, "its error is %v for %v", got.err, want.err)
	}

	if got.n != want.n {
		s.failf(what, "it reports %d bytes for %d", got.n, want.n)
	}

	s.same(want.bytes, got.bytes, what)
}

// all reads from to its end.
func all(from io.Reader) outcome {
	b, err := io.ReadAll(from)

	return outcome{bytes: string(b), n: int64(len(b)), err: err}
}

// failing is a writer that takes so many bytes and then fails with errWriter.
type failing struct {
	takes int
	took  strings.Builder
}

// Write takes what it still may.
func (f *failing) Write(b []byte) (int, error) {
	n := min(len(b), f.takes-f.took.Len())
	f.took.Write(b[:n])

	if n < len(b) {
		return n, errWriter
	}

	return n, nil
}

// sink is what a file holds once it's been written to, in memory.
type sink struct {
	held []byte
	at   int64
}

// Write writes b where the last write ended.
func (s *sink) Write(b []byte) (int, error) {
	n, err := s.WriteAt(b, s.at)
	s.at += int64(n)

	return n, err
}

// WriteAt writes b at off, with zeros before it where nothing was written.
func (s *sink) WriteAt(b []byte, off int64) (int, error) {
	if grow := off + int64(len(b)) - int64(len(s.held)); grow > 0 {
		s.held = append(s.held, make([]byte, grow)...)
	}

	return copy(s.held[off:], b), nil
}

// String returns what was written.
func (s *sink) String() string {
	return string(s.held)
}
