package sshfilesystem

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/pkg/sftp"

	"go.saifmahmud.name/pkg/ssh/sshclient"
)

const (
	// statusFailure is the code of a server's answer that it refused, and no more than that.
	statusFailure = uint32(sftp.ErrSSHFxFailure)

	// statusUnsupported is the code of one that it can't do what was asked at all.
	statusUnsupported = uint32(sftp.ErrSSHFxOpUnsupported)

	// statusExists is the code of one that a file is there already, which some servers send though only later versions of
	// the protocol have it.
	statusExists = 11

	// mostAsks is how often a server that refuses to create something is asked, while nothing is there.
	mostAsks = 5
)

// link is a disk's way to its server, from the driver's opening until it closes: one connection, or the attempt to make
// it, for everyone who uses the disk.
type link struct {
	*Driver

	// closing ends as the driver closes, and with it an attempt to connect.
	closing context.Context
	end     context.CancelFunc

	// running counts what goes on in the background: each connection is followed by a goroutine until it has ended.
	running sync.WaitGroup

	// mu guards current and last, and is never held while something connects, waits or closes.
	mu sync.Mutex

	// current is the connection in use, or the attempt to make it, or nil.
	current *connection

	// last is the connection that was lost last, until another has been made.
	last *connection
}

// connection is an SSH connection with an SFTP session on it, from the attempt to make them on.
type connection struct {
	link *link

	// made is closed once the attempt is over, with ssh and sftp, or err, set by then.
	made chan struct{}
	ssh  *sshclient.Client
	sftp client
	err  error

	// replaces is whether the server can put a file in another's place.
	replaces bool

	// broken is closed once a call has found the connection lost, and over once it has ended, with why set by then.
	broken func()
	breaks chan struct{}
	over   chan struct{}
	why    error
}

// newLink returns a link for d, with no connection yet.
func newLink(d *Driver) *link {
	closing, end := context.WithCancel(context.Background())

	return &link{Driver: d, closing: closing, end: end}
}

// ended returns why a call fails once the disk has closed, and nil until then.
func (l *link) ended() error {
	if l.closing.Err() == nil {
		return nil
	}

	return fmt.Errorf("%w: the disk has closed", ErrConnectionLost)
}

// newConnection returns a connection that's yet to be made.
func (l *link) newConnection() *connection {
	breaks := make(chan struct{})

	return &connection{
		link:   l,
		made:   make(chan struct{}),
		broken: sync.OnceFunc(func() { close(breaks) }),
		breaks: breaks,
		over:   make(chan struct{}),
	}
}

// connection returns the current connection once it's made, making it when there's none, or why it can't be. Calls that
// need it meanwhile wait for the same attempt.
func (l *link) connection() (*connection, error) {
	c := l.join()

	<-c.made

	return c, c.err
}

// join returns the current connection, made or not, starting an attempt when there's none.
func (l *link) join() *connection {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.current != nil {
		return l.current
	}

	c := l.newConnection()

	if c.err = l.ended(); c.err != nil {
		close(c.made)

		return c
	}

	last := l.last
	l.current = c
	l.running.Go(func() { l.run(c, last) })

	return c
}

// run makes c, which takes the place of last, and follows it until it has ended. The attempt is nobody's in particular, so
// only closing the disk ends it.
func (l *link) run(c, last *connection) {
	defer close(c.over)

	inUse := l.settle(c, c.make())
	close(c.made)

	if inUse {
		if last != nil {
			l.running.Go(func() { l.report(last) })
		}

		c.follow()
	}

	c.release()
}

// settle records what became of the attempt to make c, and reports whether c is in use.
func (l *link) settle(c *connection, err error) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	if closed := l.ended(); closed != nil {
		err = closed
	}

	if err != nil {
		c.err = err
		l.current = nil

		return false
	}

	l.last = nil

	return true
}

// report logs that another connection has taken the place of last, and why that one ended.
func (l *link) report(last *connection) {
	<-last.over

	l.logger.LogAttrs(l.closing, slog.LevelInfo, "sftp connection made again",
		slog.String("disk", l.name), slog.Any("error", last.why))
}

// forget makes the next call connect again, now that c is lost. It does nothing once another has taken its place.
func (l *link) forget(c *connection) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.current == c {
		l.current, l.last = nil, c
	}
}

// close ends an attempt to connect, and the connection with everything on it. It returns by the time ctx ends, and what's
// left ends by itself.
func (l *link) close(ctx context.Context) error {
	l.mu.Lock()
	l.end()
	l.mu.Unlock()

	ended := make(chan struct{})

	go func() {
		defer close(ended)

		l.running.Wait()
	}()

	select {
	case <-ended:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("closing the sftp connection: %w", contextError(ctx))
	}
}

// make connects to the server and starts SFTP on the connection.
func (c *connection) make() error {
	var err error

	c.ssh, err = c.link.connect(c.link.closing, c.link.spec, sshclient.WithName(c.link.name))
	if err != nil {
		return err //nolint:wrapcheck // sshclient's error says that it was connecting, and to where
	}

	limit := c.link.settings.sessionTimeout()

	// pkg/sftp takes no context, and only closing the connection under it ends its wait for a server that says nothing.
	ctx, cancel := context.WithTimeout(c.link.closing, limit)
	defer cancel()

	stop := context.AfterFunc(ctx, func() { _ = c.ssh.Close() })

	// However much one read asks for, no more than mostAhead of it is on the way at once. pkg/sftp sends one request more
	// than it's told.
	c.sftp.Client, err = sftp.NewClient(c.ssh.SSH(), sftp.MaxConcurrentRequestsPerFile(mostAhead/chunk-1))

	if !stop() {
		return fmt.Errorf("starting sftp: no answer within %s", limit)
	}

	if err != nil {
		return fmt.Errorf("starting sftp: %w", err)
	}

	_, c.replaces = c.sftp.HasExtension("posix-rename@openssh.com")

	return nil
}

// follow waits until the session has ended, which it does when either the server ends it or the connection under it is
// lost, or until a call has found it lost. Then it has the next call connect again, and finds out why it ended. Closing the
// disk ends the connection, and with it all of this.
func (c *connection) follow() {
	stop := context.AfterFunc(c.link.closing, func() { _ = c.ssh.Close() })
	defer stop()

	ended := make(chan struct{})

	c.link.running.Go(func() {
		defer close(ended)

		_ = c.sftp.Wait()
	})

	select {
	case <-ended:
	case <-c.breaks:
	}

	c.link.forget(c)

	// A session ends a moment before the connection under it is known to be lost. Only an answer shows which it was.
	_, _, err := c.ssh.SSH().SendRequest("keepalive@openssh.com", true, nil)

	if c.why = errors.New("the server ended the sftp session"); err != nil {
		_ = c.ssh.Close()

		// It's nil when that came first, and the connection's own word isn't there to be had.
		if c.why = c.ssh.Wait(); c.why == nil {
			c.why = fmt.Errorf("%w: %w", sshclient.ErrConnectionLost, err)
		}
	}
}

// release closes what was made of c, and waits until it has ended.
func (c *connection) release() {
	if c.ssh != nil {
		_ = c.ssh.Close() // always nil
	}

	if c.sftp.Client != nil {
		_ = c.sftp.Close()
	}
}

// explain returns err, what a call to pkg/sftp for the operation op returned, as an [*fs.PathError] with the name the
// disk was given, never the one the server knows. It says what the server answered, or what the caller did wrong. Anything
// else pkg/sftp can only return once the connection is lost, or carries what no server should say: that ends c.
func (c *connection) explain(op, name string, err error) error {
	if err == nil {
		return nil
	}

	return &fs.PathError{Op: op, Path: name, Err: c.reason(bare(err))}
}

// reason returns why a call failed, going by err, which is [bare].
func (c *connection) reason(err error) error {
	status, answered := err.(*sftp.StatusError) //nolint:errorlint // It's bare.

	switch {
	case answered && status.Code == statusUnsupported:
		return fmt.Errorf("the server says: %w", errors.ErrUnsupported)
	case answered && !strings.Contains(status.Error(), "/") && !strings.Contains(status.Error(), `\\`):
		return fmt.Errorf("the server says: %s", strings.TrimPrefix(status.Error(), "sftp: "))
	case answered:
		// The text has a path in it, and the server's paths aren't the disk's. It's quoted, which doubles a backslash.
		return fmt.Errorf("the server says: %w", status.FxCode())
	case err == io.EOF: //nolint:errorlint // It's bare.
		// Only reading has an end, and it never comes here with one.
		return errors.New("the server says: EOF")
	case settled(err):
		return err
	default:
		return c.lose(err)
	}
}

// ended returns why nothing more can be done on c, or nil while it's in use.
func (c *connection) ended() error {
	c.link.mu.Lock()
	defer c.link.mu.Unlock()

	if err := c.link.ended(); err != nil {
		return err
	}

	if c.link.current != c {
		return ErrConnectionLost
	}

	return nil
}

// lose has the next call connect again, and returns the error for the one that found the connection lost, with err.
func (c *connection) lose(err error) error {
	c.link.forget(c)
	c.broken()

	if closed := c.link.ended(); closed != nil {
		return closed
	}

	// Without err itself in the chain, which can wrap io.EOF: whoever reads would take it for the end.
	return fmt.Errorf("%w: %s", ErrConnectionLost, strings.TrimPrefix(err.Error(), "connection lost: "))
}

// bare returns err without the [*fs.PathError] some of pkg/sftp's methods put around it, which has the server's path.
func bare(err error) error {
	if problem, ok := errors.AsType[*fs.PathError](err); ok {
		return problem.Err
	}

	return err
}

// settled reports whether err, which is [bare], is an answer in the terms of package fs, or a mistake of the caller's. Each
// is the error itself: one further inside another is part of why a connection was lost.
func settled(err error) bool {
	switch err.(type) { //nolint:errorlint // See above.
	case syscall.Errno, emptyAnswerError:
		return true
	}

	return slices.Contains([]error{
		fs.ErrNotExist, fs.ErrExist, fs.ErrPermission, fs.ErrClosed, fs.ErrInvalid, errors.ErrUnsupported,
	}, err)
}

// refused reports whether err is a server's answer that says no more than that it refused. Of several mistakes OpenSSH says
// only that, and pkg/sftp's server of more.
func refused(err error) bool {
	status, answered := bare(err).(*sftp.StatusError) //nolint:errorlint // It's bare.

	return answered && status.Code != statusUnsupported
}

// unexplained reports whether err is a refusal that comes for something in the way as well as for anything else.
func unexplained(err error) bool {
	status, answered := bare(err).(*sftp.StatusError) //nolint:errorlint // It's bare.

	return answered && (status.Code == statusFailure || status.Code == statusExists)
}

// lost reports whether err means that the connection is, going by what [connection.explain] makes of it.
func lost(err error) bool {
	err = bare(err)

	_, answered := err.(*sftp.StatusError) //nolint:errorlint // It's bare.

	return err != nil && err != io.EOF && !answered && !settled(err) //nolint:errorlint // It's bare.
}

// unknown reports whether err leaves open what was asked: the connection is lost, or the answer had nothing in it.
func unknown(err error) bool {
	_, empty := bare(err).(emptyAnswerError) //nolint:errorlint // It's bare.

	return empty || lost(err)
}

// missing returns err, the answer to a request about what's at a path on the server, or [fs.ErrNotExist] when it's a mere
// refusal and a parent of it is a file or isn't there, where nothing can be.
func (c *connection) missing(at string, err error) error {
	if !refused(err) {
		return err
	}

	nowhere := false // whether nothing can be in the last that was found to be no directory

	_, lostErr := firstNotDir(c.parents(at), func(dir string) (bool, error) {
		info, statErr := c.sftp.Stat(dir)

		switch {
		case unknown(statErr):
			return false, statErr
		case statErr == nil && info.IsDir():
			return true, nil
		default:
			nowhere = statErr == nil || gone(statErr) == nil

			return false, nil
		}
	})

	switch {
	case lostErr != nil:
		return lostErr
	case nowhere:
		return fs.ErrNotExist
	default:
		return err
	}
}

// parents returns the directories below the root that what's at a path on the server is in, each in the one before it.
func (c *connection) parents(at string) []string {
	if at == c.link.root {
		return nil
	}

	var dirs []string

	for dir := path.Dir(at); dir != c.link.root && dir != path.Dir(dir); dir = path.Dir(dir) {
		dirs = append(dirs, dir)
	}

	slices.Reverse(dirs)

	return dirs
}

// firstNotDir returns which of dirs, each in the one before it, is the first that isDir says isn't a directory, or how many
// there are. It asks by halves, since whatever a directory is in is one: a name can come from anyone, with a great many
// elements, and each question is a round trip on the connection everyone shares.
func firstNotDir(dirs []string, isDir func(at string) (bool, error)) (int, error) {
	low, high := 0, len(dirs)

	for low < high {
		middle := (low + high) / 2

		there, err := isDir(dirs[middle])
		if err != nil {
			return 0, err
		}

		if there {
			low = middle + 1
		} else {
			high = middle
		}
	}

	return low, nil
}

// create calls do, which asks for something new at a path on the server, and has its error say when something is there. A
// server that refuses may say no more than that. When nothing is there by the time the driver looks, either another caller
// has just removed it or the server has a reason of its own, so it's asked again. That's safe after a refusal, and after a
// few of them the refusal is the answer.
func (c *connection) create(at string, do func() error) error {
	var err error

	for range mostAsks {
		err = do()

		if !refused(err) {
			return err
		}

		_, statErr := c.sftp.Lstat(at)

		switch {
		case statErr == nil:
			return fs.ErrExist
		case unknown(statErr):
			return statErr
		case gone(statErr) != nil, !unexplained(err):
			return err
		}
	}

	return err
}
