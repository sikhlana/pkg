package sshclient_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// flood is a command that writes without stopping.
var flood = []string{"yes"}

// output runs args on client and returns what the command wrote to its output.
func output(t *testing.T, client *sshclient.Client, args ...string) string {
	t.Helper()

	var out bytes.Buffer

	require.NoError(t, client.Run(t.Context(), args, sshclient.WithStdout(&out)))

	return out.String()
}

// requireRuns requires that client still runs commands.
func requireRuns(t *testing.T, client *sshclient.Client) {
	t.Helper()

	require.Equal(t, "still here\n", output(t, client, "echo", "still here"))
}

// writerFunc is a writer that calls a function.
type writerFunc func(p []byte) (int, error)

// Write calls f.
func (f writerFunc) Write(p []byte) (int, error) {
	return f(p)
}

// background runs a command in a goroutine and returns a channel that gets what Run returned.
func background(
	ctx context.Context,
	client *sshclient.Client,
	args []string,
	opts ...sshclient.RunOption,
) <-chan error {
	ran := make(chan error, 1)

	go func() { ran <- client.Run(ctx, args, opts...) }()

	return ran
}

// promptly returns what ran gets, failing the test when nothing comes in time to say nobody waited for the server.
func promptly(t *testing.T, ran <-chan error) error {
	t.Helper()

	select {
	case err := <-ran:
		return err
	case <-time.After(prompt):
		require.FailNow(t, "Run hasn't returned")

		return nil
	}
}

// inTheEnd returns what done gets, for work that may take a while on a busy machine.
func inTheEnd(t *testing.T, done <-chan error) error {
	t.Helper()

	select {
	case err := <-done:
		return err
	case <-time.After(eventually):
		require.FailNow(t, "it hasn't finished")

		return nil
	}
}

func TestArgumentsReachTheProgramAsGiven(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))

	assert.Equal(t, "$(id); echo 'x'\n", output(t, client, "echo", "$(id); echo 'x'"))

	args := []string{
		"first",
		"",
		"two words",
		"a\nb",
		`back\slash`,
		`"double"`,
		"*",
		"~",
		"-n",
		"$HOME",
		"`id`",
		"é",
		"&",
		"#x",
		"=foo",
		"a=b",
	}

	assert.Equal(t,
		"["+strings.Join(args, "][")+"]",
		output(t, client, append([]string{"printf", "[%s]"}, args...)...),
	)
}

func TestAProgramThatLooksLikeAnAssignmentIsAProgram(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))

	// Left bare, the shell would set a variable, run nothing and report success.
	err := client.Run(t.Context(), []string{"NAME=value"})

	var exit *ssh.ExitError

	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 127, exit.ExitStatus(), "not found")
}

func TestEveryArgumentIsQuoted(t *testing.T) {
	t.Parallel()

	lines := make(chan string, 1)
	client := connect(t, startServer(t, serverOptions{run: func(p program) int {
		lines <- p.line

		return 0
	}}).spec(t))

	// zsh, which is macOS's login shell, expands a word that starts with =, so even a harmless one is quoted.
	require.NoError(t, client.Run(t.Context(), []string{"echo", "=foo", "plain", "", "it's"}))
	assert.Equal(t, `'echo' '=foo' 'plain' '' 'it'"'"'s'`, <-lines)
}

func TestNoCommand(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))

	require.ErrorIs(t, client.Run(t.Context(), nil), sshclient.ErrNoCommand)
	require.ErrorIs(t, client.Run(t.Context(), []string{}), sshclient.ErrNoCommand)
	assert.Zero(t, s.reached(stepSession))
}

func TestACommandsInputAndOutput(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))

	var out, errs bytes.Buffer

	require.NoError(t, client.Run(t.Context(), []string{"cat"},
		sshclient.WithStdin(strings.NewReader("hello")),
		sshclient.WithStdout(&out),
		sshclient.WithStderr(&errs),
		nil,
	))
	assert.Equal(t, "hello", out.String())
	assert.Empty(t, errs.String())

	out.Reset()
	require.NoError(t, client.Run(t.Context(), []string{"sh", "-c", "echo out; echo err >&2"},
		sshclient.WithStdout(&out), sshclient.WithStderr(&errs)))
	assert.Equal(t, "out\n", out.String())
	assert.Equal(t, "err\n", errs.String())

	// More than the window x/crypto gives a program, so output nobody wants doesn't hold it up.
	require.NoError(t, client.Run(t.Context(), []string{"head", "-c", "8000000", "/dev/zero"}))
}

func TestOneBufferForBothStreams(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))

	const lines = 2000

	var both bytes.Buffer // not safe for concurrent use, so the race detector sees two writes at once

	require.NoError(t, client.Run(t.Context(), []string{
		"sh", "-c", fmt.Sprintf(`yes out | head -n %[1]d & yes err | head -n %[1]d >&2; wait`, lines),
	}, sshclient.WithStdout(&both), sshclient.WithStderr(&both)))

	assert.Equal(t, lines, strings.Count(both.String(), "out"))
	assert.Equal(t, lines, strings.Count(both.String(), "err"))
}

func TestInputTheProgramDoesntReadIsNoFailure(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))

	// x/crypto reports the copy that failed when the program exited, as a bare EOF.
	for range 5 {
		require.NoError(t, client.Run(t.Context(), []string{"head", "-c", "1"},
			sshclient.WithStdin(bytes.NewReader(make([]byte, 16<<20)))))
	}

	// A reader that never ends doesn't hold up a program that's done.
	blocked, release := io.Pipe()
	defer release.Close()

	require.NoError(t, promptly(t,
		background(t.Context(), client, []string{"true"}, sshclient.WithStdin(blocked))))
}

func TestAReaderThatFails(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))
	errRead := errors.New("disk on fire")

	err := client.Run(t.Context(), []string{"cat"},
		sshclient.WithStdin(io.MultiReader(strings.NewReader("hello"), failingReader{errRead})))

	require.ErrorIs(t, err, errRead)
	requireRuns(t, client)
}

func TestAReaderThatFailsUnderAProgramThatFails(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))

	// The reader's failure can be another command's, whose status mustn't be taken for this one's.
	first := client.Run(t.Context(), []string{"sh", "-c", "exit 1"})
	require.Error(t, first)

	err := client.Run(t.Context(), []string{"sh", "-s"},
		sshclient.WithStdin(io.MultiReader(strings.NewReader("echo no space >&2; exit 3\n"), failingReader{first})))

	exit, ok := errors.AsType[*ssh.ExitError](err)
	require.True(t, ok)
	assert.Equal(t, 3, exit.ExitStatus())
	require.ErrorIs(t, err, first)
	require.EqualError(
		t,
		err,
		"running sh: reading its input: "+first.Error()+": Process exited with status 3: no space",
	)
}

func TestInputCutShortByALostConnection(t *testing.T) {
	t.Parallel()

	// The connection drops while x/crypto is sending input, which fails with the network's own error more often than not.
	for range 20 {
		var s *server

		s = startServer(t, serverOptions{run: func(p program) int {
			go func() { _, _ = io.Copy(io.Discard, p.stdin) }()

			p.exit(0)
			time.Sleep(5 * time.Millisecond) // long enough for the client to be sending again
			s.drop()

			return -1
		}})

		// The program's status arrived, and no output was asked for, so it can also have succeeded.
		if err := connect(t, s.spec(t)).Run(t.Context(), []string{"true"}, sshclient.WithStdin(endless{})); err != nil {
			require.ErrorIs(t, err, sshclient.ErrConnectionLost)
		}
	}
}

// readerFunc is a reader that calls a function.
type readerFunc func(p []byte) (int, error)

// Read calls the function.
func (f readerFunc) Read(p []byte) (int, error) {
	return f(p)
}

func TestNoReadBeginsOnceRunHasReturned(t *testing.T) {
	t.Parallel()

	t.Run("cancelled before the server starts it", func(t *testing.T) {
		t.Parallel()

		var begun atomic.Int64

		s := startServer(t, serverOptions{})
		client := connect(t, s.spec(t))
		s.steps[stepExec].shut()

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		ran := background(ctx, client, []string{"sh", "-c", "cat > /dev/null"},
			sshclient.WithStdin(readerFunc(func(p []byte) (int, error) {
				begun.Add(1)

				return len(p), nil
			})))

		s.awaitStep(t, stepExec, 1)
		cancel()
		require.ErrorIs(t, promptly(t, ran), context.Canceled)

		s.steps[stepExec].open()
		require.Eventually(t, func() bool { return s.openSessions() == 0 }, eventually, poll)
		assert.Zero(t, begun.Load())
	})

	t.Run("cancelled while it reads", func(t *testing.T) {
		t.Parallel()

		var begun atomic.Int64

		s := startServer(t, serverOptions{})
		client := connect(t, s.spec(t))

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		ran := background(ctx, client, []string{"sh", "-c", "cat > /dev/null"},
			sshclient.WithStdin(readerFunc(func(p []byte) (int, error) {
				begun.Add(1)

				return len(p), nil
			})))

		require.Eventually(t, func() bool { return begun.Load() > 10 }, eventually, poll)
		cancel()
		require.ErrorIs(t, promptly(t, ran), context.Canceled)

		before := begun.Load()

		require.Eventually(t, func() bool { return s.openSessions() == 0 }, eventually, poll)
		assert.LessOrEqual(t, begun.Load(), before+1, "the one already under way")
	})
}

func TestAStoppedProgramIsntToldItsInputIsComplete(t *testing.T) {
	t.Parallel()

	// A reader often ends with what ended the command, as the body of a request whose client has gone does.
	for name, read := range map[string]func(ctx context.Context, p []byte) (int, error){
		"a reader that goes on": func(_ context.Context, p []byte) (int, error) { return len(p), nil },
		"a reader that ends with the context": func(ctx context.Context, _ []byte) (int, error) {
			<-ctx.Done()

			return 0, io.EOF
		},
		"a reader that fails with the context": func(ctx context.Context, _ []byte) (int, error) {
			<-ctx.Done()

			return 0, ctx.Err()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var complete atomic.Int64

			started := make(chan struct{})

			s := startServer(t, serverOptions{run: func(p program) int {
				started <- struct{}{}

				_, _ = io.Copy(io.Discard, p.stdin)

				// The end of the session ends the input too, and takes nothing more. The end of the input alone does.
				if _, err := p.stdout.Write([]byte("took it all")); err == nil {
					complete.Add(1)
				}

				return 0
			}})
			client := connect(t, s.spec(t))

			// Which of the two reaches the server first would be a race, so it's run a few times.
			for range 20 {
				ctx, cancel := context.WithCancel(t.Context())
				ran := background(
					ctx,
					client,
					[]string{"cat"},
					sshclient.WithStdin(readerFunc(func(p []byte) (int, error) {
						return read(ctx, p)
					})),
				)

				<-started
				cancel()
				require.ErrorIs(t, promptly(t, ran), context.Canceled)
			}

			require.Eventually(t, func() bool { return s.openSessions() == 0 }, eventually, poll)
			assert.Zero(t, complete.Load())
			requireUp(t, client)
		})
	}
}

// endless is a reader that never ends.
type endless struct{}

// Read fills p with whatever it holds.
func (endless) Read(p []byte) (int, error) {
	return len(p), nil
}

// failingReader is a reader that always fails.
type failingReader struct{ err error }

// Read fails.
func (r failingReader) Read([]byte) (int, error) {
	return 0, r.err
}

func TestAWriterThatFailsEndsTheCommand(t *testing.T) {
	t.Parallel()

	errFull := errors.New("disk full")

	for name, tt := range map[string]struct {
		writer writerFunc
		want   error
	}{
		"with an error":         {writer: func([]byte) (int, error) { return 0, errFull }, want: errFull},
		"by writing only a bit": {writer: func([]byte) (int, error) { return 1, nil }, want: io.ErrShortWrite},
		"with io.EOF":           {writer: func([]byte) (int, error) { return 0, io.EOF }, want: io.EOF},
	} {
		for stream, args := range map[string][]string{
			"output": flood,
			"errors": {"sh", "-c", "yes >&2"},
		} {
			t.Run(stream+" "+name, func(t *testing.T) {
				t.Parallel()

				s := startServer(t, serverOptions{})
				client := connect(t, s.spec(t))
				option := sshclient.WithStdout(tt.writer)

				if stream == "errors" {
					option = sshclient.WithStderr(tt.writer)
				}

				err := promptly(t, background(t.Context(), client, args, option))

				require.ErrorIs(t, err, tt.want)
				require.ErrorContains(t, err, "running "+args[0])
				requireRuns(t, client)
				require.Eventually(t, func() bool { return s.openSessions() == 0 }, eventually, poll, "it was stopped")
			})
		}
	}
}

// TestAWriterThatCountsMoreThanItWasGivenHasFailed has the writer's count include the prefix it adds. io.Copy stops at
// such a count, so a program that's still writing would block for good.
func TestAWriterThatCountsMoreThanItWasGivenHasFailed(t *testing.T) {
	t.Parallel()

	for name, args := range map[string][]string{
		"under a program that never stops writing": flood,
		"under a program that fails":               {"sh", "-c", "echo hello; exit 3"},
		"under a program that succeeds":            {"echo", "hello"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			client := connect(t, startServer(t, serverOptions{}).spec(t))
			prefixed := writerFunc(func(p []byte) (int, error) { return fmt.Fprintf(io.Discard, "[build] %s", p) })

			err := promptly(t, background(t.Context(), client, args, sshclient.WithStdout(prefixed)))

			require.ErrorContains(t, err, "writing its output: the writer counted")
			requireRuns(t, client)
		})
	}
}

func TestAWriterThatFailsAsTheProgramEnds(t *testing.T) {
	t.Parallel()

	errFull := errors.New("disk full")
	client := connect(t, startServer(t, serverOptions{}).spec(t))

	for _, status := range []string{"0", "3"} {
		err := client.Run(t.Context(), []string{"sh", "-c", "echo hello; exit " + status},
			sshclient.WithStdout(writerFunc(func([]byte) (int, error) { return 0, errFull })))

		require.ErrorIs(t, err, errFull, "exit %s", status)
	}
}

func TestAWriterThatFailsOnceTheCommandIsEndedDoesntHideWhy(t *testing.T) {
	t.Parallel()

	errPipe := errors.New("broken pipe")

	for name, tt := range map[string]struct {
		end  func(cancel context.CancelCauseFunc, client *sshclient.Client)
		want []error
	}{
		"by its context": {
			end:  func(cancel context.CancelCauseFunc, _ *sshclient.Client) { cancel(errShutdown) },
			want: []error{context.Canceled, errShutdown, errPipe},
		},
		"by its client": {
			end:  func(_ context.CancelCauseFunc, client *sshclient.Client) { _ = client.Close() },
			want: []error{sshclient.ErrClosed, errPipe},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			client := connect(t, startServer(t, serverOptions{}).spec(t))

			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)

			writing, release := make(chan struct{}), make(chan struct{})

			// As when an HTTP client goes away while a command streams to its response.
			ran := background(ctx, client, []string{"sh", "-c", "echo hello; exec sleep 600"},
				sshclient.WithStdout(writerFunc(func([]byte) (int, error) {
					close(writing)
					<-release

					return 0, errPipe
				})))

			<-writing
			tt.end(cancel, client)
			close(release)

			err := promptly(t, ran)

			for _, want := range tt.want {
				require.ErrorIs(t, err, want)
			}
		})
	}
}

func TestAFailedCommandSaysWhy(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))

	err := client.Run(t.Context(), []string{"ls", "/missing"})

	var exit *ssh.ExitError

	require.ErrorAs(t, err, &exit)
	assert.Positive(t, exit.ExitStatus())
	require.ErrorContains(t, err, "running ls: ")
	assert.Regexp(t, `/missing.*No such file or directory$`, err.Error())

	var errs bytes.Buffer

	err = client.Run(t.Context(), []string{"sh", "-c", "echo details >&2; exit 7"}, sshclient.WithStderr(&errs))
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 7, exit.ExitStatus())
	assert.Equal(t, "details\n", errs.String())
	assert.NotContains(t, err.Error(), "details", "the caller has them")
}

func TestOutputThatMayBeCutShortIsntASuccess(t *testing.T) {
	t.Parallel()

	for name, status := range map[string]uint32{"after status 0": 0, "after status 1": 1} {
		for stream, option := range map[string]func(w io.Writer) sshclient.RunOption{
			"output": sshclient.WithStdout,
			"errors": sshclient.WithStderr,
		} {
			t.Run(stream+" "+name, func(t *testing.T) {
				t.Parallel()

				said := make(chan struct{})

				s := startServer(t, serverOptions{run: func(p program) int {
					_, _ = p.stdout.Write([]byte("first half\n"))
					_, _ = p.stderr.Write([]byte("first half\n"))

					// sshd sends the status before it has sent the rest of the output.
					p.exit(status)
					close(said)
					<-p.stop

					return -1
				}})
				client := connect(t, s.spec(t))

				var out syncBuffer

				// It leaves its input unread, which x/crypto reports as a failed copy.
				ran := background(t.Context(), client, []string{"cat", "/backup"},
					sshclient.WithStdin(bytes.NewReader(make([]byte, 16<<20))), option(&out))

				<-said
				require.Eventually(t, func() bool { return out.Len() > 0 }, eventually, poll)
				s.drop()
				require.ErrorIs(t, inTheEnd(t, ran), sshclient.ErrConnectionLost)
			})
		}
	}
}

func TestOnlyACommandWithOutputCostsACheck(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))

	require.NoError(t, client.Run(t.Context(), []string{"true"}))
	require.Error(t, client.Run(t.Context(), []string{"false"}))
	assert.Zero(t, s.reached(stepKeepAlive))

	require.NoError(t, client.Run(t.Context(), []string{"true"}, sshclient.WithStdout(io.Discard)))
	assert.Equal(t, 1, s.reached(stepKeepAlive))
}

func TestCommandsThatEndTogetherShareTheirChecks(t *testing.T) {
	t.Parallel()

	const commands = 40

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))

	s.keepalives.shut()

	var ran [commands]<-chan error

	for i := range ran {
		ran[i] = background(t.Context(), client, []string{"true"}, sshclient.WithStdout(io.Discard))
	}

	s.awaitStep(t, stepExec, commands)
	require.Eventually(t, func() bool { return s.openSessions() == 0 }, eventually, poll)
	s.keepalives.open()

	for i := range ran {
		require.NoError(t, inTheEnd(t, ran[i]))
	}

	// x/crypto sends one at a time, so one each would hold up the client's own keepalive, over a slow link for longer than
	// it waits for an answer.
	assert.Less(t, s.reached(stepKeepAlive), commands/2)
}

func TestAFailedCommandKeepsOnlyTheEndOfItsErrors(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))

	err := client.Run(t.Context(), []string{
		"sh", "-c", "echo the first >&2; head -c 100000 /dev/zero | tr '\\0' x >&2; echo the last >&2; exit 1",
	})

	require.Error(t, err)
	assert.True(t, strings.HasSuffix(err.Error(), "xxx"+"the last"), err.Error()[len(err.Error())-20:])
	assert.NotContains(t, err.Error(), "the first")
	assert.LessOrEqual(t, len(err.Error()), 4096+100)
	assert.GreaterOrEqual(t, len(err.Error()), 4000)
}

func TestArgumentsStayOutOfTheError(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))

	err := client.Run(t.Context(), []string{"false", "s3cret"})

	require.EqualError(t, err, "running false: Process exited with status 1")
}

func TestASessionThatEndsWithNoStatus(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{run: func(p program) int {
		_, _ = p.stderr.Write([]byte("no more processes\n"))

		return -1
	}})
	client := connect(t, s.spec(t))

	err := client.Run(t.Context(), []string{"deploy", "s3cret"})

	var missing *ssh.ExitMissingError

	require.ErrorAs(t, err, &missing)
	require.NotErrorIs(t, err, sshclient.ErrConnectionLost)
	assert.Regexp(t, "no more processes$", err.Error())
	assert.NotContains(t, err.Error(), "s3cret")
	requireUp(t, client)
}

func TestACommandThatCantBeSentFailsAlone(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	other := background(ctx, client, []string{"sleep", "600"})

	s.awaitStep(t, stepExec, 1)

	for name, tt := range map[string]struct {
		argument string
		says     string
	}{
		"a NUL byte":             {argument: "s3cret\x00", says: "NUL"},
		"a script of 300 KiB":    {argument: "s3cret" + strings.Repeat("x", 300<<10), says: "bytes"},
		"one that quoting grows": {argument: "s3cret" + strings.Repeat("'", 100<<10), says: "bytes"},
	} {
		err := client.Run(t.Context(), []string{"sh", "-c", tt.argument})

		require.ErrorIs(t, err, sshclient.ErrInvalidCommand, name)
		require.ErrorContains(t, err, "running sh: ", name)
		require.ErrorContains(t, err, tt.says, name)
		assert.NotContains(t, err.Error(), "s3cret", name)
	}

	assert.Equal(t, 1, s.reached(stepSession), "nothing reached the server")
	requireRuns(t, client)

	select {
	case err := <-other:
		require.FailNow(t, "the other command ended", err)
	default:
	}
}

func TestARefusedCommand(t *testing.T) {
	t.Parallel()

	for _, step := range []string{stepSession, stepExec} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{refuse: []string{step}})
			client := connect(t, s.spec(t))

			err := client.Run(t.Context(), []string{"deploy", "s3cret"})

			require.ErrorIs(t, err, sshclient.ErrCommandRefused)
			require.ErrorContains(t, err, "running deploy: ")
			assert.NotContains(t, err.Error(), "s3cret")

			refused, ok := errors.AsType[*ssh.OpenChannelError](err)
			assert.Equal(t, step == stepSession, ok)

			if ok {
				assert.Equal(t, ssh.Prohibited, refused.Reason)
			}

			requireUp(t, client)
			require.Eventually(t, func() bool { return s.openSessions() == 0 }, eventually, poll,
				"the session it was refused in is closed")
		})
	}
}

func TestARefusedCommandWhoseContextEndsBeforeTheServerAnswers(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{refuse: []string{stepExec}})
	client := connect(t, s.spec(t))

	s.keepalives.shut()

	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)

	ran := background(ctx, client, []string{"deploy"})

	s.awaitStep(t, stepKeepAlive, 1)
	cancel(errShutdown)

	err := promptly(t, ran)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, errShutdown)

	s.allow()
	s.keepalives.open()
	requireRuns(t, client)
}

func TestACancelledCommandStops(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))

	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)

	var (
		out  bytes.Buffer // not safe for concurrent use, so the race detector sees a write after Run returns
		once sync.Once
	)

	started := make(chan struct{})
	ran := background(ctx, client, flood, sshclient.WithStdout(writerFunc(func(p []byte) (int, error) {
		once.Do(func() { close(started) })

		return out.Write(p)
	})))

	<-started
	cancel(errShutdown)

	err := promptly(t, ran)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, errShutdown)
	require.ErrorContains(t, err, "running yes: ")

	written := out.Len()

	requireRuns(t, client)
	require.Eventually(t, func() bool { return s.openSessions() == 0 }, eventually, poll)
	assert.Equal(t, written, out.Len(), "nothing is written once Run has returned")
}

func TestACancelledProgramIsAskedToStop(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))
	stopped := filepath.Join(t.TempDir(), "stopped")
	ready := &syncBuffer{}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	ran := background(ctx, client, []string{
		"sh", "-c", `trap 'touch "$0"; exit' TERM; echo ready; while :; do sleep 0.05; done`, stopped,
	}, sshclient.WithStdout(ready))

	require.Eventually(t, func() bool { return ready.Len() > 0 }, eventually, poll)
	cancel()
	require.ErrorIs(t, promptly(t, ran), context.Canceled)
	require.Eventually(t, func() bool {
		_, err := os.Stat(stopped)

		return err == nil
	}, eventually, poll)
}

func TestACancelledCommandDoesntWaitForTheServer(t *testing.T) {
	t.Parallel()

	for _, step := range []string{stepSession, stepExec} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{})
			client := connect(t, s.spec(t))

			s.steps[step].shut()

			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)

			var ran <-chan error

			left := track(t, func() { ran = background(ctx, client, []string{"sleep", "600"}) })

			s.awaitStep(t, step, 1)
			cancel(errShutdown)

			err := promptly(t, ran)
			require.ErrorIs(t, err, context.Canceled)
			require.ErrorIs(t, err, errShutdown)

			// The server catches up, and what it opened or started for nobody is ended.
			s.steps[step].open()
			left.requireNone(t)
			require.Eventually(t, func() bool { return s.openSessions() == 0 }, eventually, poll)

			if step == stepSession {
				assert.Zero(t, s.reached(stepExec), "a command doesn't start after its caller was told it didn't run")
			}

			requireRuns(t, client)
		})
	}
}

func TestASignalDoesntOvertakeTheStart(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))

	s.steps[stepExec].shut()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	ran := background(ctx, client, []string{"sleep", "600"})

	s.awaitStep(t, stepExec, 1)
	cancel()
	require.ErrorIs(t, promptly(t, ran), context.Canceled)

	// sshd loses a signal that comes before the program has a process group, and the program then runs on.
	require.Never(t, s.overtaken, 200*time.Millisecond, poll)
	s.steps[stepExec].open()
	require.Eventually(t, func() bool { return s.openSessions() == 0 }, eventually, poll, "the program was stopped")
	requireRuns(t, client)
}

func TestClosingTheClientStillStopsItsCommands(t *testing.T) {
	t.Parallel()

	for name, end := range map[string]func(cancel context.CancelFunc, client *sshclient.Client, ran <-chan error) error{
		"cancelled just before": func(cancel context.CancelFunc, _ *sshclient.Client, ran <-chan error) error {
			cancel()

			return <-ran
		},
		"running until then": func(_ context.CancelFunc, client *sshclient.Client, ran <-chan error) error {
			go func() { _ = client.Close() }()

			return <-ran
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// How far the signal gets before the connection closes is a race, so it's run a few times.
			for range 10 {
				s := startServer(t, serverOptions{})
				client := connect(t, s.spec(t))

				ctx, cancel := context.WithCancel(t.Context())
				ran := background(ctx, client, []string{"sleep", "600"})

				s.awaitStep(t, stepExec, 1)

				require.Error(t, end(cancel, client, ran))
				require.NoError(t, client.Close())
				require.Eventually(
					t,
					func() bool { return s.openSessions() == 0 },
					prompt,
					poll,
					"the program was stopped",
				)
				cancel()
			}
		})
	}
}

func TestCloseWaitsUntilTheServerHasHandledTheSignal(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))

	s.keepalives.shut()

	ctx, cancel := context.WithCancel(t.Context())
	ran := background(ctx, client, []string{"sleep", "600"})

	s.awaitStep(t, stepExec, 1)
	cancel()
	require.ErrorIs(t, promptly(t, ran), context.Canceled)

	// Closing a connection with output still unread resets it, and sshd then never reads the signal. It handles what it's
	// sent in order, so an answer to something sent after the signal says it has.
	closed := make(chan error, 1)

	go func() { closed <- client.Close() }()

	s.awaitStep(t, stepKeepAlive, 1)

	select {
	case <-closed:
		require.FailNow(t, "Close didn't wait for the server")
	default:
	}

	s.keepalives.open()
	require.NoError(t, inTheEnd(t, closed))
	require.Eventually(t, func() bool { return s.openSessions() == 0 }, prompt, poll)
}

func TestCloseIsBoundedWhateverTheServerDoes(t *testing.T) {
	t.Parallel()

	t.Run("a cancelled command it never started", func(t *testing.T) {
		t.Parallel()

		s := startServer(t, serverOptions{})
		client := connect(t, s.spec(t))
		s.steps[stepExec].shut()

		ctx, cancel := context.WithCancel(t.Context())
		ran := background(ctx, client, []string{"sleep", "600"})

		s.awaitStep(t, stepExec, 1)
		cancel()
		require.ErrorIs(t, promptly(t, ran), context.Canceled)

		// Everyone using the client is told at once, while Close waits for the command to be stopped.
		waiting := make(chan error, 1)
		closed := make(chan error, 1)

		go func() { waiting <- client.Wait() }()
		go func() { closed <- client.Close() }()

		require.NoError(t, promptly(t, waiting))
		require.ErrorIs(t, client.Run(t.Context(), []string{"true"}), sshclient.ErrClosed)

		select {
		case <-closed:
			require.FailNow(t, "Close didn't wait for the command to be stopped")
		default:
		}

		require.NoError(t, inTheEnd(t, closed))
		requireNoConnection(t, s)
	})

	t.Run("a connection through one that takes nothing", func(t *testing.T) {
		t.Parallel()

		outer, inner := startServer(t, serverOptions{}), startServer(t, serverOptions{})
		writes := newGate()
		t.Cleanup(writes.open)

		first := connect(t, outer.spec(t), stuckLink(writes))
		second := connect(t, inner.spec(t), sshclient.WithDialContext(first.DialContext))

		writes.shut()

		closed := make(chan error, 1)

		go func() { closed <- second.Close() }()

		require.NoError(t, inTheEnd(t, closed))
	})

	t.Run("a connection that won't close", func(t *testing.T) {
		t.Parallel()

		closing := newGate()
		t.Cleanup(closing.open)

		client := connect(t, startServer(t, serverOptions{}).spec(t), sshclient.WithDialContext(
			func(ctx context.Context, network, addr string) (net.Conn, error) {
				var d net.Dialer

				conn, err := d.DialContext(ctx, network, addr)

				return &blockedConn{Conn: conn, closing: closing}, err
			},
		))

		closing.shut()

		closed := make(chan error, 1)

		go func() { closed <- client.Close() }()

		require.NoError(t, inTheEnd(t, closed))
	})
}

func TestAServerThatNeverStartsACommandLeavesNothingOnceTheClientIsClosed(t *testing.T) {
	t.Parallel()

	for _, step := range []string{stepSession, stepExec} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{})
			s.steps[step].shut()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			var (
				client *sshclient.Client
				ran    <-chan error
			)

			left := track(t, func() {
				client = connect(t, s.spec(t))
				ran = background(ctx, client, []string{"sleep", "600"})
			})

			s.awaitStep(t, step, 1)
			cancel()
			require.ErrorIs(t, promptly(t, ran), context.Canceled)

			// The server still hasn't answered, and never does.
			require.NoError(t, client.Close())
			left.requireNone(t)
		})
	}
}

// stuckConn is a connection whose writes block while its gate is shut, as they do when the network stops taking data.
type stuckConn struct {
	net.Conn

	writes *gate
}

// Write writes to the connection once the gate is open.
func (c *stuckConn) Write(p []byte) (int, error) {
	c.writes.pass()

	return c.Conn.Write(p)
}

// Close closes the connection, which ends the writes that are blocked.
func (c *stuckConn) Close() error {
	err := c.Conn.Close()

	c.writes.open()

	return err
}

// stuckLink returns an option whose connection takes nothing while writes is shut.
func stuckLink(writes *gate) sshclient.Option {
	return sshclient.WithDialContext(func(ctx context.Context, network, addr string) (net.Conn, error) {
		var d net.Dialer

		conn, err := d.DialContext(ctx, network, addr)

		return &stuckConn{Conn: conn, writes: writes}, err
	})
}

func TestACancelledCommandDoesntWaitForAConnectionThatTakesNothing(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	writes := newGate()
	t.Cleanup(writes.open)

	client := connect(t, s.spec(t), stuckLink(writes))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	ran := background(ctx, client, []string{"sleep", "600"})

	s.awaitStep(t, stepExec, 1)
	writes.shut()
	cancel()

	require.ErrorIs(t, promptly(t, ran), context.Canceled)

	// Nor does one that starts while nothing moves.
	short, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()

	require.ErrorIs(t, promptly(t, background(short, client, []string{"sleep", "600"})), context.DeadlineExceeded)

	writes.open()
	requireRuns(t, client)
	require.Eventually(t, func() bool { return s.openSessions() == 0 }, eventually, poll)
}

func TestAWriterThatBlocksDoesntHoldUpTheOther(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))

	release := make(chan struct{})

	var (
		once sync.Once
		said syncBuffer
	)

	// As a caller does that reads the output only once the errors say the program is ready.
	ran := background(t.Context(), client, []string{"sh", "-c", "echo out; sleep 0.1; echo ready >&2"},
		sshclient.WithStdout(writerFunc(func(p []byte) (int, error) {
			<-release

			return len(p), nil
		})),
		sshclient.WithStderr(&said))

	defer once.Do(func() { close(release) })

	require.Eventually(t, func() bool { return said.String() == "ready\n" }, prompt, poll)
	once.Do(func() { close(release) })
	require.NoError(t, promptly(t, ran))
}

func TestWritersThatCantBeComparedAreTakenForTwo(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))

	// Comparing two funcs panics, as os/exec has to allow for too.
	discard := writerFunc(func(p []byte) (int, error) { return len(p), nil })

	require.NoError(t, client.Run(t.Context(), []string{"sh", "-c", "echo out; echo err >&2"},
		sshclient.WithStdout(discard), sshclient.WithStderr(discard)))
}

func TestRunWaitsForAWriteInProgress(t *testing.T) {
	t.Parallel()

	client := connect(t, startServer(t, serverOptions{}).spec(t))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	writing, release := make(chan struct{}), make(chan struct{})

	ran := background(ctx, client, []string{"sh", "-c", "echo hello; exec sleep 600"},
		sshclient.WithStdout(writerFunc(func(p []byte) (int, error) {
			close(writing)
			<-release

			return len(p), nil
		})))

	<-writing
	cancel()

	select {
	case <-ran:
		require.FailNow(t, "Run returned while the caller's writer was still in use")
	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	require.ErrorIs(t, promptly(t, ran), context.Canceled)
}

func TestAContextThatEndedIsWhyWhateverTheClientDoesNext(t *testing.T) {
	t.Parallel()

	starts := map[string]struct {
		step  string
		start func(ctx context.Context, client *sshclient.Client) <-chan error
	}{
		"command": {step: stepExec, start: func(ctx context.Context, client *sshclient.Client) <-chan error {
			return background(ctx, client, []string{"sleep", "600"})
		}},
		"connection": {step: stepForward, start: func(ctx context.Context, client *sshclient.Client) <-chan error {
			return dial(ctx, client, "127.0.0.1:1")
		}},
	}

	for name, tt := range ends {
		for what, work := range starts {
			t.Run(what+" on a client that's then "+name, func(t *testing.T) {
				t.Parallel()

				s := startServer(t, serverOptions{})
				client := connect(t, s.spec(t))

				s.steps[stepForward].shut()
				s.keepalives.shut()

				ctx, cancel := context.WithCancelCause(t.Context())
				defer cancel(nil)

				ended := work.start(ctx, client)
				s.awaitStep(t, work.step, 1)

				// As a program does on its way out: it cancels its work, then closes the client.
				cancel(errShutdown)
				tt.end(s, client)

				err := promptly(t, ended)
				require.ErrorIs(t, err, context.Canceled)
				require.ErrorIs(t, err, errShutdown)

				_ = waitFor(t, client)

				err = promptly(t, work.start(ctx, client))
				require.ErrorIs(t, err, context.Canceled)
				require.ErrorIs(t, err, errShutdown)
			})
		}
	}
}

func TestAContextThatEndedAlreadyRunsNothing(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errShutdown)

	err := client.Run(ctx, []string{"echo"})

	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, errShutdown)
	requireRuns(t, client)
	assert.Equal(t, 1, s.reached(stepSession))
}

func TestManyCancelledCommandsLeaveNothingBehind(t *testing.T) {
	t.Parallel()

	const workers, each = 5, 20

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))
	errs := make(chan error, workers*each)

	left := track(t, func() {
		var working sync.WaitGroup

		for range workers {
			working.Go(func() {
				for i := range each {
					// From before the session opens to well into the program's output.
					ctx, cancel := context.WithTimeout(t.Context(), time.Duration(i)*time.Millisecond)

					errs <- client.Run(ctx, flood, sshclient.WithStdout(io.Discard))

					cancel()
				}
			})
		}

		working.Wait()
	})

	for range workers * each {
		require.ErrorIs(t, <-errs, context.DeadlineExceeded)
	}

	left.requireNone(t)
	require.Eventually(t, func() bool { return s.openSessions() == 0 }, eventually, poll)
	requireRuns(t, client)
}

func TestCommandsAtOnce(t *testing.T) {
	t.Parallel()

	const callers = 10

	client := connect(t, startServer(t, serverOptions{}).spec(t))
	addr := greeter(t)

	var (
		out  [callers]bytes.Buffer
		ran  [callers]<-chan error
		open [callers]<-chan error
	)

	for i := range callers {
		ran[i] = background(t.Context(), client, []string{"echo", strconv.Itoa(i)}, sshclient.WithStdout(&out[i]))
		open[i] = dial(t.Context(), client, addr)
	}

	for i := range callers {
		require.NoError(t, inTheEnd(t, ran[i]))
		require.NoError(t, inTheEnd(t, open[i]))
		assert.Equal(t, strconv.Itoa(i)+"\n", out[i].String())
	}
}

func TestACommandLostToAServerThatStopsAnswering(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.KeepAliveInterval = keepAlive

	client := connect(t, spec)
	ran := background(t.Context(), client, []string{"sleep", "600"})

	s.awaitStep(t, stepExec, 1)
	s.answers.shut()

	require.ErrorIs(t, promptly(t, ran), sshclient.ErrConnectionLost)
	require.ErrorIs(t, waitFor(t, client), sshclient.ErrConnectionLost)
	require.ErrorIs(t, client.Run(t.Context(), []string{"true"}), sshclient.ErrConnectionLost)
}

func TestAServerThatDropsAConnectionInUse(t *testing.T) {
	t.Parallel()

	// Whether x/crypto fails the channels or says the connection is gone first is a race, so it's run a few times.
	for i := range 10 {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{})
			client := connect(t, s.spec(t))

			running := background(t.Context(), client, []string{"sleep", "600"})
			s.awaitStep(t, stepExec, 1)

			s.steps[stepExec].shut()
			s.steps[stepForward].shut()

			starting := background(t.Context(), client, []string{"sleep", "600"})
			s.awaitStep(t, stepExec, 2)

			opening := dial(t.Context(), client, "127.0.0.1:1")

			s.awaitStep(t, stepForward, 1)
			s.drop()

			for name, ran := range map[string]<-chan error{"running": running, "starting": starting, "opening": opening} {
				err := inTheEnd(t, ran)

				require.ErrorIs(t, err, sshclient.ErrConnectionLost, name)
				require.NotErrorIs(t, err, sshclient.ErrCommandRefused, name)
			}

			require.ErrorIs(t, client.Run(t.Context(), []string{"true"}), sshclient.ErrConnectionLost)

			accepted, _ := s.connections()
			assert.Equal(t, 1, accepted, "the client doesn't connect again")
		})
	}
}

func TestAServerThatDropsTheConnectionInAnswer(t *testing.T) {
	t.Parallel()

	for _, step := range []string{stepSession, stepExec, stepForward} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{})
			client := connect(t, s.spec(t))

			s.dropAtStep(step)

			attempt := dial(t.Context(), client, "127.0.0.1:1")

			if step != stepForward {
				attempt = background(t.Context(), client, []string{"true"})
			}

			require.ErrorIs(t, inTheEnd(t, attempt), sshclient.ErrConnectionLost)
		})
	}
}

func TestALostConnectionThatWontCloseHoldsNobodyUp(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	closing := newGate()
	t.Cleanup(closing.open)

	client := connect(t, s.spec(t), sshclient.WithDialContext(
		func(ctx context.Context, network, addr string) (net.Conn, error) {
			var d net.Dialer

			conn, err := d.DialContext(ctx, network, addr)

			return &blockedConn{Conn: conn, closing: closing}, err
		},
	))
	ran := background(t.Context(), client, []string{"sleep", "600"})

	s.awaitStep(t, stepExec, 1)
	closing.shut()
	s.drop()

	require.ErrorIs(t, inTheEnd(t, ran), sshclient.ErrConnectionLost)
	require.ErrorIs(t, waitFor(t, client), sshclient.ErrConnectionLost)
	require.NoError(t, client.Close())
}

func TestACommandOnAClosedClient(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	client := connect(t, s.spec(t))
	ran := background(t.Context(), client, []string{"sleep", "600"})

	s.awaitStep(t, stepExec, 1)
	require.NoError(t, client.Close())

	require.ErrorIs(t, promptly(t, ran), sshclient.ErrClosed)
	require.ErrorIs(t, client.Run(t.Context(), []string{"true"}), sshclient.ErrClosed)
	require.NoError(t, client.Wait())
}
