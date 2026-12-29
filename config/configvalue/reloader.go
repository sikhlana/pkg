package configvalue

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultInterval is the least time between checks of an opened value's files when Options.Interval is zero.
const DefaultInterval = 30 * time.Second

// maxFileSize is the largest file a value may be read from, in bytes.
const maxFileSize = 1 << 20

// Source is one input to Open: any Value or File. It's sealed.
type Source interface {
	source() (input, error)
}

// input is a source resolved for reading: a file, or a literal's bytes when path is empty.
type input struct {
	path string

	// data is behind two pointers for the reason Value's literal is: fmt would print it in a Reloader's inputs.
	data **[]byte
}

// literalInput returns the input of a literal whose bytes are data.
func literalInput(data []byte) input {
	return input{data: new(&data)}
}

// source returns the file backing v or its literal's bytes: its original text, the bytes of a []byte or a string, the
// base-10 form of an int, the shortest form of a float64, or the text form of a type that implements
// encoding.TextMarshaler.
func (v Value[T]) source() (input, error) {
	switch {
	case !v.IsSet():
		return input{}, ErrUnset
	case v.path != "":
		return input{path: v.path}, nil
	case (*v.literal).text != nil:
		return literalInput((*v.literal).text), nil
	}

	value := (*v.literal).value

	switch l := any(value).(type) {
	case []byte:
		return literalInput(l), nil
	case string:
		return literalInput([]byte(l)), nil
	case int:
		return literalInput(strconv.AppendInt(nil, int64(l), 10)), nil
	case float64:
		return literalInput(strconv.AppendFloat(nil, l, 'g', -1, 64)), nil
	}

	if m, ok := any(&value).(encoding.TextMarshaler); ok {
		text, err := m.MarshalText()
		if err != nil {
			return input{}, fmt.Errorf("%w as %s", ErrInvalidValue, typeName[T]())
		}

		return literalInput(text), nil
	}

	return input{}, fmt.Errorf("%w: a literal %s gives no bytes", ErrUnsupportedType, typeName[T]())
}

// source returns the file backing f, resolved against the working directory.
func (f File[T]) source() (input, error) {
	if f.path == "" {
		return input{}, ErrUnset
	}

	path, err := filepath.Abs(f.path)
	if err != nil {
		return input{}, fmt.Errorf("resolving %s: %w", f.path, err)
	}

	return input{path: path}, nil
}

// Options says how a Reloader names, reports and checks its value. Every field is developer wiring.
type Options[T any] struct {
	// Name labels records, as in "<name> loaded". Empty means "config value".
	Name string

	// Attrs are added to every record, such as a label per source. Never anything secret.
	Attrs []slog.Attr

	// Logger receives the records. Nil discards them.
	Logger *slog.Logger

	// Interval is the least time between checks of the files. Zero means DefaultInterval; a negative interval makes
	// opening fail with ErrNegativeInterval.
	Interval time.Duration

	// Check rejects a refreshed value that parses but mustn't replace the current one. It applies to refreshes only,
	// never to opening. Nil accepts any value that parses.
	Check func(v T) error

	// Describe returns attributes naming a value in records. Never anything secret. Nil adds none.
	Describe func(v T) []slog.Attr
}

// Open reads every source and parses their contents together with parse, one element per source in order, returning
// a Reloader holding the result. A literal source contributes its bytes and is never re-read.
//
// Every error names every file path opened, prefixing the cause, which it still matches: the file's error for one
// that can't be read, ErrFileTooLarge for one larger than 1 MiB, ErrUnset for an unset source, and parse's error.
// With only literal sources, the error names no path. It never contains a file's contents or a literal, as long as
// parse's errors don't. A negative Options.Interval fails with ErrNegativeInterval.
func Open[T any](parse func(contents [][]byte) (T, error), o Options[T], sources ...Source) (*Reloader[T], error) {
	inputs := make([]input, 0, len(sources))

	var srcErr error

	for _, s := range sources {
		in, err := s.source()

		if err != nil && srcErr == nil {
			srcErr = err
		}

		inputs = append(inputs, in)
	}

	return open(parse, o, inputs, srcErr)
}

// Open opens the value, decoding its file's contents by its type: a string with trailing \r and \n removed, a []byte as
// it is, and an int, a float64 or a type that decodes itself from text from the trimmed text. A literal is returned as
// it is and never changes. Errors are as for the package-level Open.
func (v Value[T]) Open(o Options[T]) (*Reloader[T], error) {
	if v.literal != nil {
		value := (*v.literal).value

		return open(func([][]byte) (T, error) { return value, nil }, o, []input{literalInput(nil)}, nil)
	}

	return Open(decodeContents[T], o, v)
}

// Open opens the value, decoding its file's contents as Value.Open does.
func (f File[T]) Open(o Options[T]) (*Reloader[T], error) {
	return Open(decodeContents[T], o, f)
}

// Reloader holds a value parsed from one or more sources, and refreshes it during Get once the interval has passed
// since its files were last checked. Every method is safe for concurrent use.
type Reloader[T any] struct {
	name     string
	inputs   []input
	paths    []string
	attrs    []slog.Attr
	parse    func(contents [][]byte) (T, error)
	check    func(v T) error
	describe func(v T) []slog.Attr
	interval time.Duration
	logger   *slog.Logger
	start    time.Time

	current atomic.Pointer[T]

	// lastCheck is the time of the last check, as the time since start, so it keeps start's monotonic reading.
	lastCheck atomic.Int64

	// mu guards seen and serialises checks. A reader that can't take it skips the check rather than waiting.
	mu sync.Mutex

	// seen holds a digest of each source's last contents rather than the contents, so a private key isn't kept twice.
	seen [][sha256.Size]byte
}

// open builds a Reloader over inputs, failing with srcErr when resolving a source failed, then reads and parses them
// and logs the value at Info.
func open[T any](
	parse func(contents [][]byte) (T, error),
	o Options[T],
	inputs []input,
	srcErr error,
) (*Reloader[T], error) {
	if o.Interval < 0 {
		return nil, ErrNegativeInterval
	}

	r := &Reloader[T]{
		name:     cmp.Or(o.Name, "config value"),
		inputs:   inputs,
		parse:    parse,
		check:    o.Check,
		describe: o.Describe,
		interval: cmp.Or(o.Interval, DefaultInterval),
		logger:   o.Logger,
		start:    time.Now(),
	}

	if r.logger == nil {
		r.logger = slog.New(slog.DiscardHandler)
	}

	for _, in := range inputs {
		if in.path != "" {
			r.paths = append(r.paths, in.path)
		}
	}

	r.attrs = slices.Clip(o.Attrs)

	if len(r.paths) > 0 {
		r.attrs = append(r.attrs, slog.String("paths", strings.Join(r.paths, ", ")))
	}

	if srcErr != nil {
		return nil, r.opening(srcErr)
	}

	contents, err := r.read()
	if err != nil {
		return nil, r.opening(err)
	}

	v, err := parse(contents)
	if err != nil {
		return nil, r.opening(err)
	}

	r.seen = digests(contents)

	r.current.Store(&v)
	r.log(context.Background(), slog.LevelInfo, r.name+" loaded", &v, nil)

	return r, nil
}

// opening prefixes err with every file path the Reloader opens.
func (r *Reloader[T]) opening(err error) error {
	if len(r.paths) == 0 {
		return err
	}

	return fmt.Errorf("opening %s: %w", strings.Join(r.paths, ", "), err)
}

// Get returns the current value, first refreshing it when the interval has passed and no other caller is already
// checking. It never waits for a check. A value with no file-backed source never refreshes.
func (r *Reloader[T]) Get(ctx context.Context) T {
	if r.due() && r.mu.TryLock() {
		defer r.mu.Unlock()

		// Another caller may have checked between due and TryLock.
		if r.due() {
			r.refresh(ctx)
		}
	}

	return *r.current.Load()
}

func (r *Reloader[T]) due() bool {
	return len(r.paths) > 0 && time.Since(r.start)-time.Duration(r.lastCheck.Load()) >= r.interval
}

// refresh re-reads the files and swaps in their parsed contents when they've changed. On failure it keeps the current
// value. Contents that fail to parse or the check are logged once, since they're remembered as seen; a read failure
// has no contents to remember, so it's logged at every check. Callers hold mu.
func (r *Reloader[T]) refresh(ctx context.Context) {
	r.lastCheck.Store(int64(time.Since(r.start)))

	contents, err := r.read()
	if err != nil {
		r.log(ctx, slog.LevelWarn, "reading "+r.name+" failed, keeping the last good one", nil, err)

		return
	}

	seen := digests(contents)

	if slices.Equal(seen, r.seen) {
		return
	}

	r.seen = seen

	v, err := r.parse(contents)
	if err != nil {
		r.log(ctx, slog.LevelWarn, "parsing "+r.name+" failed, keeping the last good one", nil, err)

		return
	}

	if r.check != nil {
		if checkErr := r.check(v); checkErr != nil {
			r.log(ctx, slog.LevelWarn, "rejecting "+r.name+", keeping the last good one", &v, checkErr)

			return
		}
	}

	r.current.Store(&v)
	r.log(ctx, slog.LevelInfo, r.name+" reloaded", &v, nil)
}

// log writes a record with the Reloader's attributes, then v's, when it's given and values are described, then err.
func (r *Reloader[T]) log(ctx context.Context, level slog.Level, msg string, v *T, err error) {
	attrs := slices.Clip(r.attrs)

	if v != nil && r.describe != nil {
		attrs = append(attrs, r.describe(*v)...)
	}

	if err != nil {
		attrs = append(attrs, slog.Any("error", err))
	}

	r.logger.LogAttrs(ctx, level, msg, attrs...)
}

// read returns each source's contents in turn, reading files and taking literals' bytes, and returns the first error.
func (r *Reloader[T]) read() ([][]byte, error) {
	contents := make([][]byte, 0, len(r.inputs))

	for _, in := range r.inputs {
		if in.path == "" {
			contents = append(contents, **in.data)

			continue
		}

		data, err := readFile(in.path)
		if err != nil {
			return nil, err
		}

		contents = append(contents, data)
	}

	return contents, nil
}

// readFile returns the contents of the file at path, failing with ErrFileTooLarge when it's larger than maxFileSize.
// Errors name the path, never the contents.
func readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, err
	}

	if len(data) > maxFileSize {
		return nil, fmt.Errorf("%w: %s", ErrFileTooLarge, path)
	}

	return data, nil
}

// digests returns the SHA-256 digest of each source's contents.
func digests(contents [][]byte) [][sha256.Size]byte {
	sums := make([][sha256.Size]byte, len(contents))

	for i, data := range contents {
		sums[i] = sha256.Sum256(data)
	}

	return sums
}

// decodeContents decodes a file's contents by T: a []byte as they are, and anything else from the contents with
// trailing \r and \n removed.
func decodeContents[T any](contents [][]byte) (T, error) {
	var v T

	text := contents[0]

	if _, ok := any(&v).(*[]byte); !ok {
		text = bytes.TrimRight(text, "\r\n")
	}

	err := decode(&v, text)

	return v, err
}
