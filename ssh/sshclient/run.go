package sshclient

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"

	"al.essio.dev/pkg/shellescape"
	"golang.org/x/crypto/ssh"
)

// maxErrorOutput is how much of the end of a failed command's errors its error keeps, in bytes.
const maxErrorOutput = 4 << 10

// maxLine is the longest command line sent, in bytes, which goes by OpenSSH's limit. OpenSSH ends the whole connection
// over an SSH packet of more than 256 KiB, which a line of 262,122 bytes makes. The rest is room for the padding, whose
// size depends on the cipher.
const maxLine = 256_000

// Run runs a command on the server, in a session of its own, and waits for it to end. args are the program and its
// arguments, each quoted for the POSIX shell sshd hands the command to, so the program receives exactly those.
//
// The error names the program and never its arguments, which may hold secrets. It matches:
//   - *[ssh.ExitError], with the exit status, for a program that fails. When there's no [WithStderr], it ends with the
//     last of what the program wrote there, at most 4 KiB;
//   - ctx's error and its cause, once ctx has ended, whether or not the client has ended too;
//   - the error of a [WithStdout] or [WithStderr] writer that failed;
//   - the error of a [WithStdin] reader that failed before the program ended, along with the program's if that failed;
//   - [ErrCommandRefused], [ErrConnectionLost], [ErrClosed], [ErrInvalidCommand] or [ErrNoCommand].
//
// The quoted line can be 256,000 bytes long, and many servers take no more than 128 KiB for one. Give a program more on
// [WithStdin], which has no such limit, such as a script to "sh -s". The 256,000 is OpenSSH's: a server needn't take more
// than 35,000 (RFC 4253), and another may end the whole connection over a longer line.
//
// Only a server that still answers once the program has ended is known to have sent all of its output, so a command
// given [WithStdout] or [WithStderr] costs one more round trip, and fails with [ErrConnectionLost] when none comes back.
//
// When ctx ends or a writer fails, Run returns without waiting for the server, and asks the program to stop with SIGTERM
// and closes the session as soon as the server has said it started it. A program that ignores the signal runs on, and
// the server holds its session until it exits.
//
// Run never writes to a writer after it returns, so it waits for a write in progress, however long that takes. It
// doesn't read from [WithStdin]'s reader after it returns either, except by one read already under way, and what that
// takes is lost. So give another attempt a reader of its own, rather than the same one rewound.
func (c *Client) Run(ctx context.Context, args []string, opts ...RunOption) error {
	if len(args) == 0 {
		return ErrNoCommand
	}

	var o runOptions

	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}

	line := quote(args)

	err := checkLine(line)
	if err == nil {
		err = c.run(ctx, line, o)
	}

	if err != nil {
		return fmt.Errorf("running %s: %w", args[0], err)
	}

	return nil
}

// quote returns the command line that gives a POSIX shell args, every one of them in quotes. shellescape leaves an
// argument bare when nothing in it needs escaping, but the shell takes a bare NAME=value for an assignment, and zsh
// expands a bare word that starts with =.
func quote(args []string) string {
	quoted := make([]string, 0, len(args))

	for _, arg := range args {
		q := shellescape.Quote(arg)

		if q == arg {
			q = "'" + arg + "'"
		}

		quoted = append(quoted, q)
	}

	return strings.Join(quoted, " ")
}

// checkLine fails for a line that would end the connection for everyone using it, were it sent.
func checkLine(line string) error {
	if strings.ContainsRune(line, 0) {
		return fmt.Errorf("%w: an argument has a NUL byte", ErrInvalidCommand)
	}

	if len(line) > maxLine {
		return fmt.Errorf(
			"%w: its quoted line is %d bytes, and the longest is %d",
			ErrInvalidCommand,
			len(line),
			maxLine,
		)
	}

	return nil
}

// RunOption sets an option of one [Client.Run]. A nil RunOption is skipped.
type RunOption func(*runOptions)

// runOptions holds what RunOptions set for one command.
type runOptions struct {
	stdin          io.Reader
	stdout, stderr io.Writer
}

// WithStdin gives the command r as its standard input. Without it, the input is empty. A program can't tell a reader that
// failed from one that ended, so it may take what it got for the whole: a script given to "sh -s" can run in part.
func WithStdin(r io.Reader) RunOption {
	return func(o *runOptions) {
		o.stdin = r
	}
}

// WithStdout writes the command's output to w. Without it, the output is discarded. w may be [WithStderr]'s too: if its
// type can be compared with ==, as a pointer's can, it's never written to by two goroutines at once.
func WithStdout(w io.Writer) RunOption {
	return func(o *runOptions) {
		o.stdout = w
	}
}

// WithStderr writes the command's errors to w. Without it, [Client.Run]'s error ends with the last of them when the
// command fails.
func WithStderr(w io.Writer) RunOption {
	return func(o *runOptions) {
		o.stderr = w
	}
}

// run runs line, and returns without waiting for the server once ctx or the client ends or a writer fails.
func (c *Client) run(ctx context.Context, line string, o runOptions) error {
	if err := c.enter(ctx); err != nil {
		return err
	}

	running, stop := c.during(ctx)
	defer stop()

	var last tail

	takesOutput := o.stdout != nil || o.stderr != nil

	if o.stderr == nil {
		o.stderr = &last
	}

	out := &output{fail: stop}
	in := &input{
		r: o.stdin,
		// What the reader does as ctx or the client ends can be seen here before running has ended with them.
		over:   func() bool { return running.Err() != nil || c.ended(ctx) != nil },
		halted: make(chan struct{}),
	}
	cmd := &command{client: c.goph.Client, line: line, stdin: in, started: make(chan *ssh.Session, 1)}
	cmd.stdout, cmd.stderr = out.guard(o.stdout, o.stderr)

	r, err := await(running, func() (result, error) { return cmd.execute(running), nil }, nil)

	// It may still be running. Both the signal and the close can block, on a connection that isn't moving.
	if running.Err() != nil {
		go func() {
			defer c.commands.Done()

			halted := cmd.halt()

			close(in.halted)

			// The server handles what it's sent in order, so once it has answered this it has handled the signal too.
			if halted {
				<-c.probe().answered
			}
		}()
	} else {
		close(in.halted)
		c.commands.Done()
	}

	if failure := out.close(); failure != nil {
		failure = fmt.Errorf("writing its output: %w", failure)

		// What ended the command may be why the writer failed, as when both belong to a request whose client has gone.
		if ended := c.ended(ctx); ended != nil {
			return fmt.Errorf("%w: %w", ended, failure)
		}

		return failure
	}

	if err != nil || r.unstarted {
		return c.ended(ctx)
	}

	if said := bytes.TrimSpace(last.end); r.exited && len(said) > 0 {
		r.err = fmt.Errorf("%w: %s", r.err, said)
	}

	// sshd sends a program's status before the rest of its output, and x/crypto doesn't say whether the output ended or
	// was cut short with the connection.
	if r.inDoubt || (takesOutput && !r.refused) {
		return c.explain(ctx, r.err)
	}

	return r.err
}

// command is a command line run on a session of its own.
type command struct {
	client         *ssh.Client
	line           string
	stdin          *input
	stdout, stderr io.Writer

	// started gets the session once the server has started the command, and is closed when it never will.
	started chan *ssh.Session
}

// result is how a command ended.
type result struct {
	err error

	// unstarted is whether ctx ended before the command was sent.
	unstarted bool

	// refused is whether the server refused the session, which shows that the connection is up.
	refused bool

	// exited is whether err is the program's own failure.
	exited bool

	// inDoubt is whether a lost connection could explain err.
	inDoubt bool
}

// execute runs the command and waits for it to end, not starting it when ctx ended before its session opened.
func (c *command) execute(ctx context.Context) result {
	session, err := c.client.NewSession()

	if refused, ok := refusal(err); ok {
		close(c.started)

		return result{err: fmt.Errorf("%w: %w", ErrCommandRefused, refused), refused: true}
	}

	if err != nil {
		close(c.started)

		return result{err: err, inDoubt: true}
	}

	if ctx.Err() != nil {
		close(c.started)

		_ = session.Close()

		return result{unstarted: true}
	}

	session.Stdout, session.Stderr = c.stdout, c.stderr

	if c.stdin.r != nil {
		session.Stdin = c.stdin
	}

	// The error of a refusal holds the whole line, whose arguments may be secrets.
	if session.Start(c.line) != nil {
		close(c.started)

		go func() { _ = session.Close() }()

		return result{err: ErrCommandRefused, inDoubt: true}
	}

	c.started <- session

	r := outcome(session.Wait())

	switch failure := c.stdin.failure(); {
	case failure == nil:
	case r.err == nil:
		r.err = fmt.Errorf("reading its input: %w", failure)
	default:
		// The program's comes first in the chain, since the reader's may be another command's, with a status of its own.
		r.err = fmt.Errorf("reading its input: %[2]w: %[1]w", r.err, failure)
	}

	return r
}

// outcome returns how a command ended, from what Session.Wait returned. x/crypto returns its own errors bare: one further
// inside is about another connection, such as the one that carries this.
func outcome(err error) result {
	switch err.(type) { //nolint:errorlint // See above.
	case nil:
		return result{}
	case *ssh.ExitError:
		return result{err: err, exited: true}
	case *ssh.ExitMissingError:
		return result{err: err, exited: true, inDoubt: true}
	}

	// What's left is input that couldn't be sent, to a program that exited with status 0. One that did so before it had
	// read it all isn't at fault, and gives a bare EOF.
	if err == io.EOF { //nolint:errorlint // See above.
		return result{}
	}

	return result{err: err, inDoubt: true}
}

// halt asks the program to stop and closes the session, once the server has said it started the command. sshd loses a
// signal that comes before the program has a process group, and closing the session doesn't stop the program. It reports
// whether there was one to stop.
func (c *command) halt() bool {
	session, ok := <-c.started

	if ok {
		_ = session.Signal(ssh.SIGTERM)
		_ = session.Close()
	}

	return ok
}

// input is a command's standard input. To x/crypto a reader that fails has ended, as it has to the program, and why it
// failed is kept here: x/crypto drops that when the program fails too.
type input struct {
	// r is the caller's reader, or nil.
	r io.Reader

	// over reports whether the command has been given up or [Client.Run] has returned. r isn't read from after that,
	// except by one read already under way.
	over func() bool

	// halted is closed once a command that was given up has been asked to stop, or when there was none to stop.
	halted chan struct{}

	// mu guards err: a read that's waiting outlives the command.
	mu  sync.Mutex
	err error
}

// Read reads from the caller's reader. Once the command is over, it holds the end of the input back until the program has
// been asked to stop, since the program would take what it got for the whole. A reader often ends with what ended the
// command.
func (i *input) Read(p []byte) (int, error) {
	if !i.over() {
		n, err := i.r.Read(p)

		// What a read that was waiting took is lost.
		if !i.over() {
			return n, i.keep(err)
		}
	}

	<-i.halted

	return 0, io.EOF
}

// keep returns err, or keeps it and returns [io.EOF] when it's a failure.
func (i *input) keep(err error) error {
	if err == nil || err == io.EOF { //nolint:errorlint // As io.Copy does: a wrapped one is a failure.
		return err
	}

	i.mu.Lock()
	defer i.mu.Unlock()

	i.err = err

	return io.EOF
}

// failure returns what the caller's reader failed with, or nil.
func (i *input) failure() error {
	i.mu.Lock()
	defer i.mu.Unlock()

	return i.err
}

// output is where both of a command's streams go. Nothing is written to the caller's writers once it's closed.
type output struct {
	// fail is called when a writer fails: x/crypto stops reading then, and the program would block on a full window.
	fail func()

	// writing counts the writes in progress.
	writing sync.WaitGroup

	// mu guards closed and err, and is never held during a write, so one writer that blocks doesn't hold up the other.
	mu     sync.Mutex
	closed bool
	err    error
}

// guard returns writers to stdout and stderr through o, or nil for a nil one. The two take turns when they're the same
// writer, which is then never written to by two goroutines at once.
func (o *output) guard(stdout, stderr io.Writer) (io.Writer, io.Writer) {
	var turns [2]sync.Mutex

	guarded := func(w io.Writer, turn *sync.Mutex) io.Writer {
		if w == nil {
			return nil
		}

		return &guardedWriter{output: o, w: w, turn: turn}
	}

	// Comparing two values of a type that can't be, such as a func, panics. As with os/exec, those are taken for two.
	if reflect.ValueOf(stdout).Comparable() && stdout == stderr {
		return guarded(stdout, &turns[0]), guarded(stderr, &turns[0])
	}

	return guarded(stdout, &turns[0]), guarded(stderr, &turns[1])
}

// close lets no more writes begin, waits for those in progress, and returns the first error of a writer.
func (o *output) close() error {
	o.mu.Lock()
	o.closed = true
	o.mu.Unlock()

	o.writing.Wait()

	o.mu.Lock()
	defer o.mu.Unlock()

	return o.err
}

// begin counts a write that's about to be made, and reports whether it may be.
func (o *output) begin() bool {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.closed {
		return false
	}

	o.writing.Add(1)

	return true
}

// end counts a write as done, keeping the first error and failing the command for it.
func (o *output) end(err error) {
	defer o.writing.Done()

	o.mu.Lock()
	defer o.mu.Unlock()

	if err != nil && o.err == nil {
		o.err = err
		o.fail()
	}
}

// guardedWriter is one of a command's streams, written to a caller's writer while its output is open.
type guardedWriter struct {
	output *output
	w      io.Writer

	// turn is held during a write, and shared with the other stream when both have the same writer.
	turn *sync.Mutex
}

// Write writes p to the caller's writer, or drops it once the output is closed.
func (g *guardedWriter) Write(p []byte) (int, error) {
	g.turn.Lock()
	defer g.turn.Unlock()

	if !g.output.begin() {
		return len(p), nil
	}

	n, err := g.w.Write(p)

	// x/crypto stops reading at a wrong count as it does at an error.
	switch {
	case err != nil:
	case n < len(p):
		err = io.ErrShortWrite
	case n > len(p):
		err = fmt.Errorf("the writer counted %d bytes of %d", n, len(p))
	}

	g.output.end(err)

	return n, err
}

// tail keeps the last maxErrorOutput bytes written to it.
type tail struct {
	end []byte
}

// Write keeps the end of what was written so far and p.
func (t *tail) Write(p []byte) (int, error) {
	t.end = append(t.end, p...)
	t.end = slices.Delete(t.end, 0, max(0, len(t.end)-maxErrorOutput))

	return len(p), nil
}
