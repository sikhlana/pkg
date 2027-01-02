package filesystemtest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/filesystem"
)

const (
	// diskName is the name of the disk a driver is under.
	diskName = "test"

	// aDirectory is what [subject.tree] says of a directory.
	aDirectory = "a directory"

	// newFile are the flags that create a file or empty the one that's there, and open it to read and write.
	newFile = os.O_RDWR | os.O_CREATE | os.O_TRUNC

	// aFile, bFile and aDir are the files and the directory most cases have, and alpha and beta are what their files hold.
	aFile = "a.txt"
	bFile = "b.txt"
	aDir  = "dir"
	alpha = "alpha"
	beta  = "beta"

	// fileMode and dirMode are the modes of what the suite creates.
	fileMode = 0o644
	dirMode  = 0o755
)

// subject is a disk over the driver under test. Its methods take one step of a case each, and a call to the driver that
// never returns fails the case rather than hanging it. A step runs in a goroutine of its own, so what comes of it is
// checked once it's back.
type subject struct {
	*filesystem.FS

	t      *testing.T
	driver *watched
	lc     *fxtest.Lifecycle
}

// newSubject returns an open disk over driver, whose root has to be empty, and closes it when t ends.
func newSubject(t *testing.T, driver filesystem.Driver) *subject {
	t.Helper()

	return openSubject(t, &watched{Driver: driver, w: newWatch()})
}

// another returns an open disk of the suite's own, in memory, for the same case. Its driver is watched along with the
// case's, since a step can use both.
func (s *subject) another() *subject {
	s.t.Helper()

	return openSubject(s.t, &watched{Driver: filesystem.NewMemory(), w: s.driver.w})
}

// openSubject returns an open disk over driver, as newSubject does.
func openSubject(t *testing.T, driver *watched) *subject {
	t.Helper()

	s := &subject{t: t, driver: driver}
	s.FS, s.lc = diskOver(t, driver)

	s.start()
	t.Cleanup(s.stop)

	require.Empty(t, s.tree(), "the disk has to start empty: each driver needs a root of its own")

	return s
}

// start opens the disk, on a context that ends as soon as it's open, as an app's start does.
func (s *subject) start() {
	s.t.Helper()
	s.must("opening the disk", func() error { return s.within(s.lc.Start) })
}

// stop closes the disk.
func (s *subject) stop() {
	s.t.Helper()
	s.must("closing the disk", func() error { return s.within(s.lc.Stop) })
}

// within calls fn with a context of its own, since the test's has ended by the time a cleanup runs.
func (s *subject) within(fn func(ctx context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.t.Context()), callWait)
	defer cancel()

	return fn(ctx)
}

// call returns what fn does, a step of the case that may make many calls to the driver. It fails the test, naming what,
// once one of those has taken callWait, or all of them together stepWait, and leaves the step behind.
func (s *subject) call(what string, fn func() error) error {
	s.t.Helper()

	returned := make(chan error, 1)

	go func() { returned <- fn() }()

	looking := time.NewTicker(callWait / 50)
	defer looking.Stop()

	for began := time.Now(); ; {
		select {
		case err := <-returned:
			return err
		case <-looking.C:
			if stuck := s.driver.w.stuck(); stuck != "" {
				s.failf(what, "the driver's %s didn't return within %s", stuck, callWait)
			}

			if time.Since(began) > stepWait {
				s.driver.w.giveUp()
				s.failf(what, "it isn't over after %s", stepWait)
			}
		}
	}
}

// must fails the test, naming what, unless fn returns no error.
func (s *subject) must(what string, fn func() error) {
	s.t.Helper()
	require.NoError(s.t, s.call(what, fn), what)
}

// refusal is a call that has to fail: with an error matching is, and not matching not, unless they're nil.
type refusal struct {
	call func() error
	is   error
	not  error

	// orUnsupported is whether the call is one not every storage can do, which may fail as that instead.
	orUnsupported bool
}

// refuses fails the test, naming what, unless r's call fails as r says.
func (s *subject) refuses(what string, r refusal) {
	s.t.Helper()

	err := s.call(what, r.call)
	require.Error(s.t, err, "%s was reported as done", what)

	if r.is != nil && (!r.orUnsupported || !errors.Is(err, errors.ErrUnsupported)) {
		require.ErrorIs(s.t, err, r.is, what)
	}

	if r.not != nil {
		require.NotErrorIs(s.t, err, r.not, what)
	}
}

// keeps fails the test unless each of refusals, in the order of their names, fails as it says and changes nothing on the
// disk.
func (s *subject) keeps(refusals map[string]refusal) {
	s.t.Helper()

	before := s.tree()

	for _, what := range slices.Sorted(maps.Keys(refusals)) {
		s.refuses(what, refusals[what])
		require.Equal(s.t, before, s.tree(), "%s failed, and changed the disk", what)
	}
}

// supports is must for what not every storage can do: when fn fails as unsupported it says so in the test's output, and
// returns false.
func (s *subject) supports(what string, fn func() error) bool {
	s.t.Helper()

	err := s.call(what, fn)

	if errors.Is(err, errors.ErrUnsupported) {
		s.t.Logf("not supported: %s", what)

		return false
	}

	require.NoError(s.t, err, what)

	return true
}

// each calls fn from n goroutines at once, once all of them are there, and returns what each returned.
func (s *subject) each(what string, n int, fn func(i int) error) []error {
	s.t.Helper()

	errs := make([]error, n)

	s.must(what, func() error {
		var running sync.WaitGroup

		start := make(chan struct{})

		for i := range n {
			running.Go(func() {
				<-start

				errs[i] = fn(i)
			})
		}

		close(start)
		running.Wait()

		return nil
	})

	return errs
}

// write writes contents to the named file, which it creates with the directories above it, and closes it.
func (s *subject) write(name, contents string) {
	s.t.Helper()
	s.must("writing "+name, func() error { return s.WriteReader(name, &body{left: contents}) })
}

// mkdir creates the named directory.
func (s *subject) mkdir(name string) {
	s.t.Helper()
	s.must("making the directory "+name, func() error { return s.Mkdir(name, dirMode) })
}

// contents returns what the named file holds.
func (s *subject) contents(name string) string {
	s.t.Helper()

	var got []byte

	s.must("reading "+name, func() error {
		var err error

		got, err = s.ReadFile(name)

		return err
	})

	return string(got)
}

// holds fails the test unless the named file holds contents.
func (s *subject) holds(name, contents string) {
	s.t.Helper()
	s.same(contents, s.contents(name), name)
}

// same fails the test, naming what, unless got is want, without printing either when they're long.
func (s *subject) same(want, got, what string) {
	s.t.Helper()

	const printed = 200

	if len(want) <= printed && len(got) <= printed {
		require.Equal(s.t, want, got, what)

		return
	}

	if want == got {
		return
	}

	at := 0

	for at < min(len(want), len(got)) && want[at] == got[at] {
		at++
	}

	require.FailNow(s.t, what+" has other bytes", "%d of them for %d, and the first that differs is at %d", len(got),
		len(want), at)
}

// failf fails the test, naming what, with the message format and args give.
func (s *subject) failf(what, format string, args ...any) {
	s.t.Helper()
	require.FailNow(s.t, what+": "+fmt.Sprintf(format, args...))
}

// describe returns what the disk says of name.
func (s *subject) describe(name string) os.FileInfo {
	s.t.Helper()

	var info os.FileInfo

	s.must("describing "+name, func() error {
		var err error

		info, err = s.Stat(name)

		return err
	})

	return info
}

// list returns the names in the named directory, in the order a listing gives them.
func (s *subject) list(name string) []string {
	s.t.Helper()

	return namesOf(s.listed(name))
}

// listed returns what a listing of the named directory says.
func (s *subject) listed(name string) []os.FileInfo {
	s.t.Helper()

	var infos []os.FileInfo

	s.must("listing "+name, func() error {
		var err error

		infos, err = s.ReadDir(name)

		return err
	})

	return infos
}

// visits is how many names a walk has visited.
type visits int

// another counts one more, and returns an error once there are more than the suite ever writes, as there are for ever when a
// listing holds the directory itself. Each can be a level deeper, so the walk has to end before its stack does.
func (v *visits) another() error {
	*v++

	if *v > mostVisits {
		return fmt.Errorf("the walk never ends: it has visited %d names, and the suite writes fewer", *v)
	}

	return nil
}

// tree returns everything on the disk, by name: what a file holds, or that it's a directory.
func (s *subject) tree() map[string]string {
	s.t.Helper()

	var visited visits

	found := map[string]string{}

	s.must("reading the whole disk", func() error {
		return s.Walk(".", func(name string, info os.FileInfo, err error) error {
			if err == nil {
				err = visited.another()
			}

			if err != nil || name == "." {
				return err
			}

			if info.IsDir() {
				found[name] = aDirectory

				return nil
			}

			contents, err := s.ReadFile(name)
			found[name] = string(contents)

			return err
		})
	})

	return found
}

// open opens the named file, and closes it when the test ends if nothing has by then.
func (s *subject) open(name string, flag int) *opened {
	s.t.Helper()

	return s.openAs("opening "+name, name, func(name string) (afero.File, error) {
		return s.OpenFile(name, flag, fileMode)
	})
}

// openAs is open with a way of its own of opening the file, which the output calls what.
func (s *subject) openAs(what, name string, open func(name string) (afero.File, error)) *opened {
	s.t.Helper()

	o := &opened{s: s, name: name}

	s.must(what, func() error {
		var err error

		o.File, err = open(name)

		return err
	})

	// The driver's file is closed once, whoever does it: see [watchedFile].
	s.t.Cleanup(func() {
		_ = s.call("closing "+name, func() error {
			_ = o.Close()

			return nil
		})
	})

	return o
}

// opened is a file the suite opened, whose methods of its own take one step of a case each, as a [subject]'s do.
type opened struct {
	afero.File

	s    *subject
	name string
}

// writes writes part to the file, and fails the test unless it reports that it wrote all of it.
func (o *opened) writes(part string) {
	o.s.t.Helper()
	o.s.must(fmt.Sprintf("writing %q to %s", part, o.name), func() error {
		n, err := o.Write([]byte(part))

		return counted(int64(n), err, len(part))
	})
}

// seeks moves the file to offset from its start.
func (o *opened) seeks(offset int64) {
	o.s.t.Helper()
	o.s.must("seeking in "+o.name, func() error { return second(o.Seek(offset, io.SeekStart)) })
}

// isAt fails the test unless the file says that it's at want when it's asked to move by nothing from whence.
func (o *opened) isAt(whence int, want int64) {
	o.s.t.Helper()
	o.s.must("asking where "+o.name+" is", func() error {
		at, err := o.Seek(0, whence)

		if err == nil && at != want {
			return fmt.Errorf("it says %d, and it's at %d", at, want)
		}

		return err
	})
}

// readsAt fails the test unless the bytes at offset off are want.
func (o *opened) readsAt(off int64, want string) {
	o.s.t.Helper()

	got := make([]byte, len(want))

	o.s.must(fmt.Sprintf("reading %d bytes of %s at %d", len(want), o.name, off), func() error {
		n, err := o.ReadAt(got, off)

		if n == len(got) && err == io.EOF { //nolint:errorlint // The end may come with the last of it, as itself.
			err = nil
		}

		return counted(int64(n), err, len(got))
	})
	o.s.same(want, string(got), o.name)
}

// reads fails the test unless the next bytes of the file are want.
func (o *opened) reads(want string) {
	o.s.t.Helper()

	got := make([]byte, len(want))

	o.s.must("reading on in "+o.name, func() error { return second(io.ReadFull(o, got)) })
	o.s.same(want, string(got), o.name)
}

// ends fails the test unless the file has nothing more to read.
func (o *opened) ends() {
	o.s.t.Helper()
	o.s.refuses("reading past the end of "+o.name, refusal{
		is: io.EOF, call: func() error { return second(o.Read(make([]byte, 1))) },
	})
}

// closes closes the file.
func (o *opened) closes() {
	o.s.t.Helper()
	o.s.must("closing "+o.name, o.Close)
}

// copiesFrom copies all of from to the file, and fails the test unless it reports n bytes.
func (o *opened) copiesFrom(from io.Reader, n int) {
	o.s.t.Helper()
	o.s.must("copying to "+o.name, func() error {
		copied, err := io.Copy(o.File, from)

		return counted(copied, err, n)
	})
}

// body is a reader that gives what's left a few KiB at a time, as a request's body does, and then fails with err, or ends
// when it's nil. It has no quicker way of copying.
type body struct {
	left string
	err  error
}

// Read gives the next part.
func (b *body) Read(p []byte) (int, error) {
	const part = 4 << 10

	if b.left == "" {
		if b.err != nil {
			return 0, b.err
		}

		return 0, io.EOF
	}

	n := copy(p, b.left[:min(len(b.left), part)])
	b.left = b.left[n:]

	return n, nil
}

// text returns n bytes that tell where they are.
func text(n int) string {
	var b strings.Builder

	for i := 0; b.Len() < n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}

	return b.String()[:n]
}

// namesOf returns the names of infos, in order.
func namesOf(infos []os.FileInfo) []string {
	names := make([]string, 0, len(infos))

	for _, info := range infos {
		names = append(names, info.Name())
	}

	return names
}

// second returns the error of a call that returns something besides.
func second[T any](_ T, err error) error {
	return err
}

// errMiscounted is the error for a call that reports another number of bytes than it was given, and no error.
var errMiscounted = errors.New("miscounted")

// counted returns err, a call's that did n bytes, or errMiscounted when there's none and n isn't want.
func counted(n int64, err error, want int) error {
	if err == nil && n != int64(want) {
		return fmt.Errorf("%w: %d bytes reported for %d, and no error", errMiscounted, n, want)
	}

	return err
}
