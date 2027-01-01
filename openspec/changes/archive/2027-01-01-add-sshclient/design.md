# Design

## Context

See proposal.md for why, and specs/ for the behaviour. What shapes the approach, read from the sources of goph v1.5.2,
`golang.org/x/crypto` v0.61.0, skeema/knownhosts v1.3.3 and shellescape v1.6.1:

- `goph.Client` is a struct around an `*ssh.Client` and goph's own `Config`, which only its constructors read. One built
  as `&goph.Client{Client: c}` works.
- goph's constructors call `ssh.Dial`, which takes no context and applies its timeout to the TCP connection alone. A
  server that accepts and then says nothing hangs them.
- goph's `Cmd` joins the program and its arguments with spaces, unquoted. When its context ends it sends SIGINT and
  returns, leaving the session open, a goroutine blocked for good on an unbuffered channel, and the copy into the
  caller's writer still running.
- x/crypto tries each authentication method name once. A key and an agent given as two public key methods are one name,
  so the second is never tried.
- x/crypto's `knownhosts` checks a key but doesn't narrow the negotiation to the types a file lists. A server with
  several host keys may present one that isn't listed, which reads as a changed key. skeema/knownhosts adds the lookup
  and marks which entries are authorities. Its list of algorithms isn't usable as it is, though: it adds `ssh-rsa`, the
  SHA-1 signature, for an RSA key, and takes an authority's own key type for the type of the certificates it signed.
- When an address has no entry and its port isn't 22, skeema's callback tries port 22 if the file has any `*` pattern,
  and accepts a key listed there. x/crypto's default algorithms, used when none are given, include `ssh-rsa`.
- x/crypto checks a certificate's signature by its authority without refusing SHA-1.
- `NewSession`, `Session.Start` and `SendRequest` take no context and block until the server answers. `Session.Signal`
  and `Session.Close` don't wait for an answer, but block while the connection can't take their message.
- When the server refuses to run a command, the error `Session.Start` returns holds the whole command line. A server
  with `MaxSessions 0`, OpenSSH's setting for allowing only tunnels, refuses the session itself instead.
- When a connection drops, x/crypto ends its channels first and wakes `Wait` last, so whatever was using a channel fails
  before the client is known to be gone: a running command with `ExitMissingError`, anything opening or starting with a
  bare `EOF`.
- Connections opened through a server refuse every deadline, and report a zero remote address. Closing one sends a
  message; a read on it ends only when the server answers, or when the connection carrying it ends.
- The agent client takes no context. Listing and signing block on its socket, and signing can wait for a person.
- OpenSSH keeps a closed session until its program exits, and counts it against `MaxSessions`, 10 by default. It doesn't
  pass signals to a session with a forced command.
- `knownhosts` reads files by path only, never bytes.

## Goals / Non-Goals

**Goals:**

- One place that gets authentication, host keys and bounded connecting right, for command runners and tunnels alike.
- A client simple enough for the dialer to own: one connection, with a clear end.

**Non-Goals:**

- Reconnecting, sharing and deadlines on tunnelled connections. The dialer has a use for them and command runners don't.
  It wraps these connections to give them deadlines, and ending a read that's already waiting when one is closed belongs to
  that wrapper: here such a read waits for the server's answer, or for the client's connection to close.
- Named clients. The dialer names its connections, and a tool that runs commands picks its hosts at runtime. A
  `ProvideClient` can be added later without breaking anything.
- Telemetry. x/crypto has no OpenTelemetry instrumentation to wire, and the dialer couldn't use one here: telemetry's
  exporters will dial through it, so a tracer provider would be a cycle.
- Remote shells that aren't POSIX, setting remote environment variables, and terminals.

## Decisions

### 1. A Provider that takes a context and connects

```go
type Provider func(ctx context.Context, spec Spec, opts ...Option) (*Client, error)
```

`Spec` is `Config` beside embedded `Settings`, as in every client module. The Provider validates the Config, then checks
the Settings under their field paths, then connects before it returns. The other Providers take no context because they
connect lazily, or, for amqpclient, while the graph is built. This one is called at runtime, for hosts chosen at
runtime, so its caller has a context that should end it.

Connecting lazily was rejected: every method would then need a context and a connect error, and the dialer, which is the
lazy caller, already has the place to do it.

`Module` provides `NewProvider`, whose `ProviderParams` holds an optional `*slog.Logger`. Options are `WithName`, which
puts `client` on every record, and `WithDialContext` (Decision 6). A nil Option is skipped.

### 2. Config and settings

| Key | Type | Rule |
|-----|------|------|
| addrs | []string | required; each a non-empty host and a port from 1 to 65535, `ErrInvalidAddress` under `addrs[i]` |
| user | string | required |
| key | configvalue.Bytes | PEM; this or agent_socket_path, else `ErrNoCredentials` under `key` |
| passphrase | configvalue.String | needs key, else `ErrPassphraseWithoutKey` |
| agent_socket_path | string | a Unix socket |
| known_hosts_file | string | required unless insecure_ignore_host_key |
| insecure_ignore_host_key | bool | with known_hosts_file set, `ErrKnownHostsUnused` under `known_hosts_file` |

- `addrs` follows redisclient and amqpclient: host:port, no default port. A tool talking to one host lists one.
- `agent_socket_path` keeps the module from reading `SSH_AUTH_SOCK`, which the constitution bars. An operator maps it
  with the module's own variable, such as `MY_SVC_SSH_AGENT_SOCKET_PATH=$SSH_AUTH_SOCK`.
- `known_hosts_file` is a plain path, since the library reads files only by path, and the module reads it itself for
  each connection. There's no default path: `~/.ssh/known_hosts` depends on who runs the process.
- `ErrKnownHostsUnused` mirrors tlsconfig's `ErrCAUnused`: a file that's set and never read would look like protection.
- `insecure_ignore_host_key` is there because without it, a tool whose internal hosts are in no file would keep its own
  SSH code. `@cert-authority` is the way to list many hosts at once, and the README says so first.

`Settings` holds `ConnectTimeout` (`DefaultConnectTimeout`, 10s, as the data clients have) and `KeepAliveInterval`
(`DefaultKeepAliveInterval`, 15s), both `validate:"gte=0"`. There's no reload interval, because nothing is held between
connections: each call reads the files.

### 3. One attempt per address, bounded as a whole

The key and the known hosts are read once per Provider call, before anything is dialled, so a missing file fails fast.
The caller's context ends that at once too, though a file on a network mount can block whoever opens it, and an encrypted
key takes as long to open as whoever made it chose. What's still reading is left behind until the read ends. The connect
timeout bounds each address and not this step, which no server has a part in.

Then, for each address in order:

1. derive a context with `ConnectTimeout` from the caller's;
2. open a connection to the agent, when there is one, and list its keys;
3. look the address up in the known hosts (Decision 5);
4. open the connection with the dial function, a `net.Dialer` unless `WithDialContext` gave another;
5. run `ssh.NewClientConn` in a goroutine, with the address as configured, so the host key is checked under the
   operator's name for the server;
6. take its result, or, when the context ends first, close the connection and the agent's and return without waiting.
   A handshake that succeeds after that is closed;
7. close the agent's connection, which only the handshake needs.

Closing alone wouldn't bound step 5. A handshake can be waiting on the agent, whose socket is another connection, and
closing a connection that runs through another SSH server doesn't end a read on it until that server answers. A deadline
wouldn't either, since such a connection refuses them. Steps 2 and 4 run in the same goroutine for the same reason.

The agent gets a connection per attempt, because a request it never answers blocks every later one on the same
connection, and the next address needs a working one.

A failure at step 2 ends the call: it's the same agent for every address. So does the caller's context ending. Any other
failure moves on, since the next address may be a healthy bastion whatever is wrong with this one, and host keys are
checked on each. If all fail, the errors are joined, each prefixed with its address. If one connects, each earlier
failure is logged at Warn, since a bastion that's always skipped is something to fix.

What ends the call is decided at step 2 itself, not from the error: a function given to `WithDialContext` may connect to a
bastion of its own and fail with the same kind of error, which says nothing about the next address. A handshake's failure
is put in this module's terms where the handshake fails, for the same reason.

OpenSSH's own agent waits for a person's confirmation inside its request handler, so it can't answer the next attempt's
connection either. Listing then runs out of time and ends the call. That's bounded and it's the truth, so it stays, but
the error keeps the failures of the addresses before it.

An error for a context that ended matches both the context's error and its cause, here, in `Run` and in `DialContext`.
Returning `context.Cause` alone wouldn't match `context.Canceled` for a caller that set a cause, as cli and queue do,
and x/crypto's `DialContext` returns the context's error without the cause.

### 4. Authentication one key at a time

`ssh.ClientConfig.AuthCallback` offers the keys, each as an `ssh.PublicKeys` of its own: the key's first, then the
agent's, until the server accepts one. x/crypto tries what the callback returns whatever it tried before, so its one try
per method name doesn't apply. The configured key comes first, since servers cut a client off after a few failures and an
agent may hold many keys. For the same reason a key that's both configured and in the agent is offered once. A server
that takes no public keys is offered none.

One `ssh.PublicKeys` holding every key was the first plan, and works until a key can't sign, as one on an unplugged token
or whose confirmation was declined can't. x/crypto ends the whole method there, and the keys after it are never offered.
It doesn't tell the callback why a method failed either, so the agent's keys are wrapped to note it, and when nothing
else works the error says which key couldn't sign and why.

An agent that can't be reached fails the call even when there's a key. It was configured, and carrying on without it
turns up later as an unexplained refusal.

The key goes through `configvalue.Open`, so its errors name the file and never its contents. A parse error is replaced,
never wrapped, so nothing depends on what the parser quotes:

- `ErrPassphraseRequired`: the key is encrypted and there's no passphrase;
- `ErrWrongPassphrase`: the passphrase doesn't open it. The parser says so with `x509.IncorrectPasswordError`, but not
  always: it calls an empty passphrase something else, and about 16 wrong ones in 4,000 for an older PEM key, whose
  encryption has no check of its own. So an empty one counts, and so does an older key that decrypts to something that
  isn't a key;
- `ErrPassphraseUnused`: the key isn't encrypted, found by parsing it again without the passphrase;
- `ErrInvalidKey`: anything else. That includes an encrypted key whose cipher or type x/crypto doesn't support, which the
  right passphrase doesn't help, so the message names that possibility.

### 5. Host keys through skeema/knownhosts

`knownhosts.NewDB(file)` gives the callback and, from `HostKeys(addr)`, the address's entries, each marked as an
authority or a host's own key. The module works out the algorithms from those, rather than use the library's list:

- no entry: the attempt fails with `ErrHostKeyUnknown` before dialling. That also keeps the library's callback from
  accepting a key listed for port 22 on another port, and x/crypto's defaults, SHA-1 among them, from ever applying;
- any authority: every certificate algorithm, since an authority's key type says nothing about the types it signs;
- a host's own key: the algorithms of its type.

Only algorithms in `ssh.SupportedAlgorithms().HostKeys`, which leaves out the insecure ones, are kept. If that leaves
none, the attempt fails with `ErrNoHostKeyAlgorithm`, since an empty list would mean the defaults.

A callback around the library's then:

- refuses a revoked key with `ErrHostKeyRevoked`. For a certificate it asks the library about the certified key and the
  authority's too, since for a revoked one x/crypto returns only text;
- refuses a certificate its authority signed with an insecure algorithm, with `ErrNoHostKeyAlgorithm`;
- refuses a key or an authority that isn't among the address's entries with `ErrHostKeyChanged`;
- accepts a certificate it would refuse, other than for a revoked key, when the key in it is one of the address's own
  entries. The server has proved it holds that key, and OpenSSH falls back to it the same way;
- checks by itself whether a certificate is a host's and valid for this one now, with x/crypto's `ssh.CertChecker`. When the
  file has a `*` pattern, skeema's callback tries port 22 after any failure on another port and keeps only the second
  error, which hid an expired certificate behind "no authorities for hostname". For a plain key it does no harm: a
  failure that names lines for the address is kept, and with no such line the pattern's are the ones that count;
- passes a zero TCP address as the remote one. The check goes by name, but x/crypto parses the address first, and a
  supplied connection's may not be a host and a port.

Certificates are offered before the listed keys, so a server that has one answers with it. When that isn't accepted, a
listed key of another type isn't tried: a server with another authority's certificate for its Ed25519 key is refused
although its ECDSA key is listed. That's kept, and the spec says so. Offering the listed keys first would
refuse a server with a valid certificate over an outdated line for it, which is likelier, and OpenSSH 10.6's own client
refuses the first case the same way, as a host that has changed.

Checking against the entries also keeps the port strict when a pattern does match the address: a key listed for that host
on port 22 alone is refused on another, where OpenSSH would fall back to it. The README gives `ssh-keyscan -p` for that.
The exception is a line that also has a `*` pattern: the library then takes it for every name on it, on any port. That's
that host's own key, and OpenSSH takes it too, so it's documented rather than changed.

One behaviour comes from x/crypto and is documented rather than changed: a line that doesn't parse is skipped, a mistyped
`@revoked` among them, unless no line parses.

The unknown, changed and revoked sentinels are exported. x/crypto's own error stays matchable in each where it
has one. Other refusals, such as an expired certificate, carry x/crypto's message alone.

x/crypto compares a certificate's principals with the host as they are, so one signed for a pattern such as `*.internal` is
refused, where OpenSSH accepts it. The README says so. Accepting patterns can be added later without breaking anyone.

A server that offers none of the listed types fails the negotiation before any callback runs. That becomes
`ErrNoHostKeyAlgorithm` too, saying which types are listed and which the server has.

The library's errors for a file it can't scan don't name it, so the module adds the path.

Doing the lookup ourselves, by handing the callback a fake key and reading its error, was considered. The library does
that, and handles hashed names, patterns and ports. It's a thin wrapper over x/crypto with no other dependency.

With `insecure_ignore_host_key`, the callback is `ssh.InsecureIgnoreHostKey` and each connection logs a warning.

### 6. The way to the server is an option

`WithDialContext(func(ctx context.Context, network, addr string) (net.Conn, error))` replaces the `net.Dialer`. It covers
a host behind a bastion, by passing the first client's `DialContext`, and later the dialer module's, without either
module importing the other. A config key for jump hosts would need a second set of credentials and host keys inside the
first, and the dialer will do that by name. A nil function leaves the `net.Dialer`, as it does in `http.Transport`, so an
app can pass one it may not have.

### 7. Client owns goph's, and doesn't embed it

```go
func (c *Client) Run(ctx context.Context, args []string, opts ...RunOption) error
func (c *Client) DialContext(ctx context.Context, network, addr string) (net.Conn, error)
func (c *Client) Goph() *goph.Client
func (c *Client) Wait() error
func (c *Client) Close() error
```

Embedding `*goph.Client` would put its `RunContext` and `Command`, which don't quote, on our client beside `Run`, one
autocompletion away. Behind `Goph()` they take a deliberate step, and its godoc says what they lack. `Goph()` is there
for SFTP: `NewSftp`, `Upload` and `Download`.

Copying files isn't a guarantee of this module: goph's helpers take no context and write straight to
the target, and `Upload` drops an error from closing the remote file. The README lists that beside the example.

Dropping goph for x/crypto and pkg/sftp was considered. It would save one dependency, and every user would then write
the same upload and download code.

The client keeps its own end: a channel closed once, with the first reason. A failed keepalive and x/crypto's `Wait`
returning both end it with `ErrConnectionLost`, wrapping the cause when there is one, and `Close` ends it with
`ErrClosed`. `Run`, `DialContext` and `Wait` all watch that channel, so none waits for a server that has gone. `Wait`
returns nil when `Close` was the first reason, since that's the end the caller asked for. `Close` returns nil however
often it's called, and after the connection was lost, when `Wait` keeps saying so. The dialer needs `Wait` to know when
to connect again.

When the connection drops, an operation's own failure reaches it before that channel closes. So a failure that a lost
connection could explain, `ExitMissingError` from a command, input that couldn't be sent, or anything but an
`OpenChannelError` from opening or starting, is checked first. So is every end of a command the caller takes output
from, whatever its status: sshd sends the status before the rest of the output, and x/crypto doesn't say whether the
output ended or was cut short, so a success could be missing half of it. The client sends a keepalive request, and the
first of these decides.

- It's answered: the failure was the operation's own, and is returned as such.
- It fails: the client ends with `ErrConnectionLost`, and that's returned. x/crypto's bare `io.EOF` becomes
  `io.ErrUnexpectedEOF` as its cause, so nothing that was cut short matches what a reader takes for a normal end.
- The context ends: its error and cause are returned, and the client is left alone. Others share it, and a slow answer
  isn't a lost connection; the keepalive decides that on its own schedule.
- The client ends: its reason is returned.

When both have ended, the context's error is returned, whichever was first. A program on its way out cancels its work and
then closes the client, and the cancel is why the work ended.

The check costs a round trip, when something has already failed or a command was given `WithStdout` or `WithStderr`.
Waiting a moment for the client's end instead would be a guess at how long that takes. Watching our own `net.Conn` for a
failed read would cost nothing, but isn't as sure: x/crypto also ends its channels on a disconnect message or a protocol
error, with no read having failed.

A connection from `DialContext` is checked the same way when a stream ends. x/crypto ends a read with a bare `io.EOF`
whether the other side ended the stream or the SSH connection went, so data that was cut short would look complete. A
wrapper returns `io.EOF` only once the server has answered, and what ended the client otherwise. It keeps the answer for
each direction, so a stream costs one round trip, and doesn't wait for one once its own caller has closed it, when reads
return `net.ErrClosed`. A stream that had ended, and is read to its end only after the client has, counts as cut short:
x/crypto doesn't say which came first.

A write that x/crypto fails with a bare `io.EOF` while the client is up returns an error wrapping `syscall.EPIPE`, as a
`net.TCPConn`'s does. `io.Copy` and loops like it take a bare `io.EOF` for the end of what they read, and so for success.
The error says whether the other side closed the connection or the caller had ended its own side.

The wrapper keeps `CloseWrite`, which callers look for by type assertion, and it fails as a write does. A first `Close`
returns nil, since x/crypto's fails only when there's nothing left to close, and a second one `net.ErrClosed`. Writes take
turns: `net.Conn` allows several at once, and x/crypto builds a stream's packets in one buffer, so two would send each
other's data and both report success. A write waiting its turn ends when the connection is closed, and one that's blocked
stops neither `Close` nor reads.

Reads take turns too. When a stream ends, x/crypto's buffer wakes only one of those waiting, and the others would wait for
good. The next in turn finds the end for itself. One that's waiting its turn ends at once with the tunnel or the client,
unless the turn is free: what arrived before the client ended can still be read then.

Since the connections refuse deadlines, closing one is how a driver or an HTTP transport cancels, so `Close` never waits
for the link. x/crypto writes the close in its caller's goroutine, which on a link that takes nothing lasts until the
keepalive gives up, so that has a goroutine of its own. The close still goes after everything written before it, and the
goroutine ends with the client at the latest. A write that's blocked returns at the same moment. x/crypto may still be
sending then, and the caller's buffer is the caller's again, so a write is handed over in copies of at most 32 KiB, which
is one packet. That costs a goroutine and a copy for each: over loopback 1.7 µs on a write of 100 bytes that took 15, and
4 µs on 32 KiB that took 36. A read that's waiting still ends only with the server's answer, as the godoc says.

`DialContext` refuses a host name with a NUL byte or of more than 255 bytes with `ErrInvalidAddress`, before anything is
sent. OpenSSH ends the whole connection over the first, and over a packet as long as the second can make, as it does for
a command line (Decision 8). 255 is above the 253 characters a host name can have. x/crypto also takes the network `unix`,
which this module doesn't document, so a socket's path is held to the same.

A client that runs through another therefore has why that one ended inside its own cause, `ErrClosed` included. So what
an error is about is decided by whose it is, never by searching its chain: `Wait` and `Close` compare the client's own
reason, and x/crypto's own errors, which it returns bare, are matched bare. That goes for a refused channel, a program's
exit and a failed negotiation.

x/crypto sends one such request at a time. Callers therefore share: one is in flight, and everyone who asks meanwhile
gets the next. One each could queue for longer than the client's own keepalive waits, and close a healthy connection.

`Close` ends the client at once for everyone using it. It then waits in the caller's goroutine, since a program often
exits right after it, until each command that was running or being stopped (Decision 8) has been, and closes the
connection. Both together take at most 2 seconds: a server that has gone never answers, and closing a connection that
the caller supplied (Decision 6) can block.

x/crypto's client is safe for concurrent use, sessions included, and ours adds only the end and the keepalive, so
`Client` is too.

### 8. Running a command

`Run` quotes every argument with `shellescape.Quote` and runs the line on a session of its own, not through goph's
`Cmd`. shellescape leaves an argument bare when nothing in it needs escaping, and those are put in quotes as they are:
the shell takes a bare `NAME=value` in the program's place for an assignment, runs nothing and reports success, and zsh
expands a bare word that starts with `=`. The program's name is quoted too, so a forced command that parses
`SSH_ORIGINAL_COMMAND` itself may not take the line, which the README says. One goroutine opens the session, sets its
streams from `WithStdin`, `WithStdout` and `WithStderr`, starts the command and waits for it. `Run` waits for the first
of:

- that goroutine's result;
- the context ending;
- the client ending (Decision 7);
- one of the caller's writers failing.

For the last three it starts another goroutine that sends SIGTERM and closes the session once the server has answered the
request to start the command, and returns without waiting for it, since both can block on a connection that isn't moving.
A session that opens after the context has ended is closed without starting anything. x/crypto stops reading when a
writer fails, and the program would then block on a full window until the context ended. It does so at a wrong count too,
such as that of a writer that adds a prefix and counts it, so that's a failure as well.

The signal waits for the answer because sshd sends it to the program's process group, which doesn't exist until the
program has got going. An earlier signal is lost, with `killpg: No such process` in sshd's log, and closing the session
doesn't stop the program either. Measured against OpenSSH 10.2 in a container, with `sleep` cancelled at points spread
over the first 4 ms:

| Signal sent | Left running, quiet machine | Left running, every CPU busy |
|---|---|---|
| at once | 525 of 95,000 | 2,484 of 60,000 |
| once the server has answered | 0 of 95,000 | 430 of 55,000 |

It isn't quite zero on a quiet machine either: two longer runs left 2 and 1 of 145,000. sshd answers right after it
forks, so a program that's slow to be scheduled can still miss the signal. A second SIGTERM 250 ms later, before closing
the session, left none of 60,000 on the busy machine. It was left out: a program that takes longer than that to
shut down would get two, and many treat the second as "quit now", CLIs built on this repo's cli module among them. The
README names what's left as a limit.

A stopped command counts as done, for `Close`, once the server has answered a keepalive request sent after the signal.
Having sent the signal isn't enough: closing a socket with output still unread resets the connection, and sshd then stops
without reading what came before. sshd handles what it's sent in order, so its answer says the signal was handled. With
the client closed right after the cancel, a program that writes without stopping was left running 24 times of 150 when
`Close` only waited for the signal to be sent, and 0 of 500 when it waited for the answer.

The cost: against a server that never answers the request, the session and its goroutines stay until it answers or the
client ends.

A command that would end the connection for everyone sharing it is refused with `ErrInvalidCommand` before anything is
sent. OpenSSH drops a client over a NUL byte in a command line, and over an SSH packet of more than 256 KiB. Measured
against OpenSSH 10.2, it takes a line of 262,121 bytes and not one of 262,122, which is that packet less its header and
the least padding. The limit is 256,000 bytes, since the padding depends on the cipher. The user's shell usually stops
sooner, on Linux at 131,071 bytes, but that failure is the command's alone. Other servers may take less, which wasn't
tried: RFC 4253 only asks 35,000 bytes of a packet, and one that gets more may end the connection for everyone. Standard
input has no such limit.

To keep the promise about the caller's writers, both are wrapped, sharing a closed flag, the first write error and a count
of the writes in progress. `Run` closes them before it returns, which lets no more begin and waits for those that have.
The lock that guards these isn't held during a write. It was at first, and a caller that reads its output only after a
line on the errors then hung, since a writer that blocks held up the other. The two take turns only when both options
were given the same writer, as with `os/exec`. Writers of a type that can't be compared, such as a func, are taken for two.

SIGTERM rather than goph's SIGINT, because it's the polite request to stop that a program without a terminal expects.
Neither it nor closing the session kills a program that ignores it. Until such a program exits, OpenSSH holds its
session, and with it the client's goroutines and one of the server's `MaxSessions`. The README says so.

Two calls into the caller's code can't be interrupted, and the README names both. A write that never returns holds
`Run`, as the promise needs it to. A `Read` on standard input doesn't: x/crypto leaves that goroutine behind, so it
outlives `Run`, and what it takes is lost.

Nothing else is read once the command has been given up or `Run` has returned. The one read already under way can be one
that was let through just before, and reaches the reader just after. Only waiting for it would stop that, and it may be
blocked: it happened to 19 of 67,200 cancelled commands on an overloaded machine, and to 5 with a flag under a lock. Left
alone, x/crypto would go on reading until the session is closed, and would start to only then when
the server is slow to start the command. The end of the input that follows is held back until the signal has been sent
and the session closed. The program would otherwise take what it got for the whole, and a reader often ends with what
ended the command, as a request's body does. Against OpenSSH 10.2, with a reader that ends with the context, 5 of 400
cancelled uploads were kept as whole before, and 0 of 6,000 since.

That can't be promised for a program the signal doesn't stop. Closing its session ends its input all the same, and it
can't tell. sshd passes no signal to a forced command, and 20 of 20 of those kept what they had. Leaving the session open
instead would leave the program waiting for good, and one of the server's `MaxSessions` with it. The README says so.

A reader that fails ends the program's input, as with `os/exec`, and doesn't stop the program, which can't tell. x/crypto
reports the reader's failure only when the program exits with status 0, so the reader is wrapped to keep it, and `Run`'s
error matches it whatever the status. The program's own `*ssh.ExitError` comes first in the chain, since the reader's
failure can be another command's, with a status of its own.

A writer often fails because of what ended the command, as when a command streams to an HTTP response whose client has
gone. So once the context or the client has ended, the error matches that, its cause and the writer's failure together,
and a writer that fails first is reported alone.

Failures are wrapped as `running <program>: <cause>`, with `*ssh.ExitError` still matchable. The arguments stay out,
since a password is often one of them. Once the connection is known to be up (Decision 7), any failure of `Session.Start`
becomes `ErrCommandRefused` without x/crypto's error, which holds the whole line. A refused session does too, with its
`OpenChannelError`, which holds none of it. A server whose sessions are all in use answers the same way, so the godoc
says the sentinel can mean that. With no `WithStderr`, a buffer keeps the last
4 KiB of the program's errors and the message ends with them, as the constitution asks of a command's error. An empty
command is `ErrNoCommand`.

There's no option to log output line by line. `log.NewWriter` is an `io.Writer`, so an app passes one, and the module
needs no dependency on log.

### 9. Keepalive

One goroutine per client sends `keepalive@openssh.com` as a global request an interval after each answer, in a goroutine
of its own because it blocks. When an interval passes with no answer it logs a warning, ends the client with
`ErrConnectionLost`, then closes the connection, in that order, since closing may block. Any answer counts, a refusal
included, which is how servers answer a request they don't know. The goroutine ends with the client.

One interval both spaces and bounds the requests, so a dead link is noticed within two. Each wait has a timer of its own.
A ticker for both would fire late after the process was paused, then again on its old schedule, which can be sooner than
the answer can come. A request behind another (Decision 7) has its interval from when it's sent, once that one is
answered, which is a sign of life too. OpenSSH's separate count was left out until someone needs it.

## Risks / Trade-offs

- [goph is a small project] → Only `Goph()` exposes it. Its constructors and command code aren't used, so replacing it
  would break callers of `Goph()` alone.
- [Quoting assumes a POSIX shell] → Documented. A server whose user has another shell needs its own quoting, through
  `Goph()`.
- [Keepalives share the connection with bulk transfers, so a link too full to answer within 15s is closed] → The
  interval is a setting, and TCP moves something in 15s on any link worth tunnelling through.
- [A command that ignores SIGTERM holds a server session, and enough of them stop new ones] → Documented. A caller that
  runs such programs wraps them in `timeout`, or connects again.
- [`DialContext` returns connections that refuse deadlines, which drivers rely on] → The README and godoc say so, and
  the dialer wraps them.
- [A process frozen for longer than the interval while a keepalive is in flight drops the connection as it resumes] →
  Known, and left as it is: it's too rare to be worth a grace period, and the caller connects again as after any loss.
- [skeema/knownhosts opens the known hosts file twice, so one replaced in between, a window of about 54 µs for a small
  file, can have the new one's markers on the old one's lines] → Known: a server that both trust can be refused, or a
  host's key for port 22 taken on another port, but never a key the file doesn't list for that host, and the next attempt
  works.
- [`insecure_ignore_host_key` could reach production] → Off by default, logged on every connection, and refused beside a
  known hosts file.

## Testing

Unit tests run against an in-process server built with x/crypto on 127.0.0.1:0, which can stall at each step, refuse
commands, present chosen host keys and certificates and drop keepalives, and against an agent served on a Unix socket in
a temporary directory, which can stop answering. One integration test runs against OpenSSH in a container, skipped under
`-short`, for what only a real server shows: quoting through a real shell, programs that stop and ones that don't,
signature algorithms, a server that allows only tunnels, and goph's upload and download.

## Migration Plan

One pull request: the module, its README row, `go.work` and `cmd/pkg`'s generated index. Merging publishes
`ssh/sshclient` 0.1.0 and `cmd/pkg` 0.1.7. Nothing depends on it yet, so there's nothing to roll back beyond a fix
release. The dialer change starts once 0.1.0 is published.

The rationale in Decisions 3 to 8 is in `docs/ssh.md`.

## Decided during implementation

Task 1.1 checked every claim in Context against the module cache sources of goph v1.5.2, x/crypto v0.61.0,
skeema/knownhosts v1.3.3 and shellescape v1.6.1 on 2026-12-31. They all hold. Of those about OpenSSH, the integration
test checks that a closed session counts until its program exits, and a run by hand against OpenSSH 10.2 that a forced
command gets no signal. Four more behaviours turned up that the code has to allow for:

- **A program that exits with status 0 without reading all its input.** The copy into the closed session fails, and
  `Session.Wait` returns a bare `io.EOF`, as if the command had failed. `Run` returns nil for it, as `os/exec` does for a
  broken pipe. A reader's own end never reaches `Wait`. A connection lost after the status arrived gives the same, which
  the check of Decision 7 tells apart when the caller takes the output.
- **A known hosts file with no lines, or only comments, isn't an error to x/crypto**, which reports a file only when it
  has invalid lines and no valid one. Such a file has no entry for any address, so `ErrHostKeyUnknown` names the file.
- **x/crypto matches a line's key whatever its marker**, so a server presenting an authority's key as its own passes its
  check. The callback compares a plain key with the address's host keys, and a certificate's authority with its
  authorities.
- **`net.Dialer` gives up at a context's deadline by a timer of its own**, which can go off just before the context's.
  Its bare `i/o timeout` then matches neither the context's error nor its cause, so a failure once the deadline has
  passed waits for the context to say so.

## Review fixes

Round 1 of the implementation review, 2026-12-31. Each came with a failing repro, and each now has a test that failed
before the fix. The decisions above hold the reasons.

1. **A command cancelled just before `Close` kept running** (Decisions 7 and 8). `Close` now waits, for at most 2 seconds
   in all, until the server has handled the signal of every command running or being stopped. Against OpenSSH, 96 of 100
   programs were left before and 0 of 100 since. Waiting only until the signal was sent still left 24 of 150 programs that
   write without stopping, so it waits for an answer sent after it. Tests: `TestClosingTheClientStillStopsItsCommands`,
   `TestCloseWaitsUntilTheServerHasHandledTheSignal`, and "cancelled programs are gone though their clients close at once"
   against OpenSSH.
2. **Output cut short by a lost connection was a success** (Decision 7). A command given `WithStdout` or `WithStderr` is
   checked before its result is returned, whatever its status: a program such as `diff` or `grep` uses status 1 for an
   answer, whose output can be cut short just the same. Checks are shared between commands that end together, and the
   client's keepalive has its interval from when it's sent, so many checks on a slow link can't close a healthy connection.
   Tests: `TestOutputThatMayBeCutShortIsntASuccess`, `TestOnlyACommandWithOutputCostsACheck`,
   `TestCommandsThatEndTogetherShareTheirChecks`, `TestAKeepaliveBehindAnotherHasItsWholeInterval`.
3. **A certificate that wasn't accepted blocked a listed key** (Decision 5). The key in it is now checked against the
   address's own entries, revocation still first. Tests: three cases of `TestHostKeysThatAreTrusted`, two of
   `TestHostKeysThatAreRefused`.
4. **A line too long for an SSH packet, and**
5. **a NUL byte, ended the connection for everyone** (Decision 8). Both fail with `ErrInvalidCommand`, with a requirement of
   their own in the spec. Tests: `TestACommandThatCantBeSentFailsAlone`, and "the longest line sent leaves the connection
   up" against OpenSSH.
6. **`Close` blocked on a connection that carries this one and isn't moving.** It returns within its 2 seconds. Test:
   `TestCloseIsBoundedWhateverTheServerDoes`.
7. **A pattern doesn't match an IPv6 address on another port.** skeema/knownhosts drops the brackets when it looks the
   address up on port 22. No code change: the README says to list such an address with its port. Test:
   `TestAnIPv6AddressOnAnotherPortNeedsALineWithItsPort`.
8. **An agent's key that can't sign stopped those after it** (Decision 4). Keys are offered one at a time, and the signing
   failure is kept for when none works. Tests: `TestAnAgentsKeyThatCantSignDoesntStopTheNext`,
   `TestWhyAnAgentsKeyCouldntSignIsKept`, `TestAServerThatTakesNoKeysIsOfferedNone`.
9. **A keepalive wasn't always given its interval** (Decision 9). Each wait has a timer of its own. Test:
   `TestAPausedProcessKeepsItsConnection`, which pauses a process of its own.

Round 2, 2026-12-31, the same way.

1. **An argument could reach the shell bare** (Decision 8), so `Run` of `NAME=value` returned nil though nothing ran. Every
   argument is quoted now. Tests: `TestAProgramThatLooksLikeAnAssignmentIsAProgram`, `TestEveryArgumentIsQuoted`, and `=foo`
   and `a=b` in `TestArgumentsReachTheProgramAsGiven`.
2. **A writer that failed once the context had ended hid the context's error** (Decision 8). The error matches both. Test:
   `TestAWriterThatFailsOnceTheCommandIsEndedDoesntHideWhy`.
3. **A failure inside the caller's `WithDialContext` function was taken for this connection's own** (Decision 3): an agent it
   couldn't reach ended the call before the next address, and an algorithm it couldn't agree on became this host's
   `ErrNoHostKeyAlgorithm`. Both are decided where the failure arises. Test:
   `TestASupplyFunctionsOwnSSHFailureIsntThisConnections`.

The order of host key types stays as it was, and the spec now says what it means (Decision 5). Test:
`TestAnotherTypeListedBesideAnAuthorityIsntTried`.

Round 3, 2027-01-01, the same way.

1. **A tunnelled stream cut short by the end of the client looked complete** (Decision 7). Reads and writes on it now say
   which ended, with a requirement of their own in the spec. A client is judged by its own reason, not by what the error of
   the one carrying it holds, and the three other places that searched a chain for x/crypto's errors match them bare. Tests:
   `tunnel_test.go`, and the third case of `TestASupplyFunctionsOwnSSHFailureIsntThisConnections`.
2. **An empty passphrase was reported as an invalid key** (Decision 4). Test:
   `TestAPassphraseThatDoesntOpenTheKeyIsntTheKeysFault`.
3. **A key on a line that also has a pattern counts on any port** (Decision 5). No code change: the README says so. Test: a
   case of `TestHostKeysThatAreTrusted`.
4. **A forced command that parses its line may not take the quotes** (Decision 8). No code change: the README says so.

Round 4, 2027-01-01, the same way.

1. **Two writes at once on a tunnelled connection sent each other's data** (Decision 7). They take turns. Tests:
   `TestWritesAtOnceArriveWhole`, `TestABlockedWriteStopsNeitherReadsNorClose`.
2. **Closing a tunnelled connection returned x/crypto's own errors** (Decision 7). Test: `TestClosingATunnel`.
3. **A writer that blocked held up the other stream's** (Decision 8). Tests: `TestAWriterThatBlocksDoesntHoldUpTheOther`,
   `TestWritersThatCantBeComparedAreTakenForTwo`.
4. **An address could end the connection for everyone** (Decision 7), with a requirement of its own in the spec. Test:
   `TestAnAddressThatCantBeSentFailsAlone`. Everything else a caller can hand over was then tried against OpenSSH 10.2 while
   a command shared the connection. Only a Unix socket's path had the same problem, and is refused the same way. The rest
   fail or work alone: host names with spaces, a newline or bytes that aren't UTF-8, an empty one and one of 253 bytes,
   ports 0 and 65536, an address with no port, the network `udp`, a socket's path of 255 bytes, 20 MiB in one write and on
   standard input, an empty write, `CloseWrite` and `Close` twice, a write after `Close`, 60,000 arguments, arguments that
   aren't UTF-8, and 200 connections at once.

The same round's load runs, fourteen copies of the unit suite at once, turned up faults in the tests alone. The test
server signalled a program's process group once, which one that's just forking can escape, and then waited for it. It now
signals until none is left. Several tests gave healthy work a deadline meant for the stall beside it, which
is longer now.

Round 5, 2027-01-01, the same way.

1. **A command cancelled just before its client was closed reported `ErrClosed`** (Decision 7). A context that has ended is
   reported first, for connections too. Test: `TestAContextThatEndedIsWhyWhateverTheClientDoesNext`.
2. **A reader's failure was lost when the program failed too** (Decision 8). The error matches both, and the godoc and
   README say that the program can't tell. Test: `TestAReaderThatFailsUnderAProgramThatFails`.
3. **A write to a tunnelled connection the other side had closed failed with a bare `io.EOF`** (Decision 7). Test: the last
   three cases of `TestATunnelledWriteSaysWhyItFailed`.
4. **The right passphrase was called wrong for a key x/crypto can't decrypt** (Decision 4). Besides an unknown cipher, that
   went for older PEM keys of type DSA or on a curve SSH doesn't use. Tests: three cases of `TestKeysThatCantBeUsed`.
5. **Input cut short by a lost connection returned the network's own error** (Decision 7). Confirmed: 40 of 60 commands that
   exited with status 0, whose server read their input until the connection dropped. Without a server that reads, the
   window fills and nothing is being sent, so it doesn't show. Test: `TestInputCutShortByALostConnection`.
6. **The spec promised turns for any one writer given for both streams**, which can't hold for a type that can't be
   compared. The requirement says so now.

The load runs, fourteen copies of the unit suite at once, turned up one more fault in the code. Something that the caller
or the end of the client had stopped could be put down to something else, when the server's answer was ready as well:

- a write to a tunnelled connection, ended by the caller's own `Close`, said the other side had closed it. It returns
  `net.ErrClosed` now, whatever the server says;
- opening a connection, ended by closing the client while a command was still being stopped, returned a bare
  `context canceled`. It returns `ErrClosed` now.

It showed once in 168 runs, in `TestABlockedWriteStopsNeitherReadsNorClose`. With the window widened by 5 ms, 21 of 40
writes and 19 of 40 openings got it wrong before, and none since.

The rest were limits in the tests that a busy machine can pass, and one fault in the test server, which round 6 found.

Round 6, 2027-01-01, the same way.

1. **A cancelled command went on reading the caller's input after `Run` had returned** (Decision 8), and a reader that ended
   with the context could have the program take a part for the whole. Tests: `TestNoReadBeginsOnceRunHasReturned`,
   `TestAStoppedProgramIsntToldItsInputIsComplete`, and "a cancelled program doesn't take its input for complete" against
   OpenSSH.
2. **Closing a tunnelled connection waited for a link that wasn't taking anything** (Decision 7). Tests:
   `TestClosingATunnelNeverWaitsForTheLink`, `TestWhatWasWrittenBeforeATunnelIsClosedArrives`. The second needed the test
   server to deliver what came before a close, as sshd does.

The load runs found one more fault in the test server. A client now and then hadn't noticed a dropped connection after 10
seconds. The server starts real programs, and a child has a copy of every open socket until its `exec` is done, so closing
one told nobody until then. Measured with plain TCP in a process that starts programs, under the same load: up to 451 ms
from the close until the other side read the end, as long as the slowest program took to start, and 8 ms in one that
starts none. The server shuts the connection down first now, which took that to 26 ms.

github.com/pkg/sftp, which goph brings, went to v1.13.13 for GO-2026-7077, a fault in its server, which nothing here
uses. The spec says that a context that has ended comes before the end of the client, and Risks names the frozen process.

Round 7, 2027-01-01, the same way.

1. **What a lost client returned matched `io.EOF`** (Decision 7), so a loop that stops there took a part for the whole. Test:
   `TestALostClientNeverLooksLikeANormalEnd`, for a client that runs through another too.
2. **A tunnelled connection still took writes once the client had ended**, until the SSH connection had closed (Decision 7).
   Its life is part of the client's now. Test: `TestTunnelledWritesEndWithTheClientBeforeItsConnectionDoes`. The godoc and
   README say that a waiting read ends when that connection has closed.
3. **The longest command line is OpenSSH's** (Decision 8). No code change: the godoc, the README and the spec say so.

The spec says that no read of the caller's reader begins once running has returned, the README how to close a client after a
tunnelled write, and Non-Goals that ending a waiting read is the dialer's. Through sshd, 1 of 720 writes of 1 MiB lost its end
when the connection and the client were closed right after it.

Round 8, 2027-01-01, the same way.

1. **Of several reads waiting on a tunnelled connection, only one ended with it** (Decision 7). They take turns. Tests:
   `TestEveryWaitingReadEndsWithTheTunnel`, `TestAReadWaitingItsTurnDoesntWaitForTheServer`, `TestReadsAtOnceLoseNothing`.
2. **A certificate refused on another port was reported as having no authority** when the file had a pattern (Decision 5).
   Plain keys weren't affected. Test: `TestAPatternForOtherHostsDoesntChangeWhyAHostIsRefused`.
3. Comments that ran past the others' width are wrapped.

Round 9, 2027-01-01, the same way. Risks names the known hosts file that's replaced while it's read.

Its other finding was that a read of the caller's reader can still begin after `Run` has returned. The spec promised
otherwise, and now allows the one read already under way (Decision 8).

Round 10, 2027-01-01, the same way.

1. **The context didn't end a connect that was still reading its files** (Decision 3). Test:
   `TestTheContextEndsConnectingWhileItsFilesAreRead`.
2. **A host certificate signed for a pattern is refused** (Decision 5). No code change: the README says so.

After round 10, 2027-01-01: **a configured key that's also in the agent was offered twice** (Decision 4).
OpenSSH counts both, so with five other keys in the agent and only the last one accepted, it refused the client with "Too
many authentication failures". Test: `TestAKeyThatsAlsoInTheAgentIsOfferedOnce`.

A further review, 2027-01-01, went through the module's code with a Go checklist. Both findings are fixed.

1. **A writer that counted more than it was given made `Run` hang** until the context ended, once the program had filled the
   window, and under a program that failed nothing said that its output was cut short (Decision 8). Test:
   `TestAWriterThatCountsMoreThanItWasGivenHasFailed`.
2. **A nil function given to `WithDialContext` ended the process**, since it was called in a goroutine of the module's
   (Decision 6). Test: `TestANilSupplyFunctionLeavesTheDefault`.

## Outcome

Built in one pull request, as planned: `ssh/sshclient` 0.1.0 and `cmd/pkg` 0.1.7. "Decided during implementation" and
"Review fixes" hold every deviation. The largest are the keys being offered one at a time, the connections from
`DialContext` being wrapped, and `Close` waiting for cancelled commands to be stopped.

Changed after the change was archived, in the same pull request: **goph is gone** (Decision 7). Only SFTP came from it, which
is `github.com/pkg/sftp` underneath, and that takes an `*ssh.Client` directly. `Client.SSH` returns the x/crypto client in
place of `Goph`, and the client holds that itself. Modules that use this one no longer carry goph, pkg/sftp, kr/fs or
pkg/errors, and goph's unquoted commands are no longer one call away. It was done before the first release, since removing an
export later is a breaking change. No requirement in the spec named goph, so none changed. Where the decisions, the proposal
and the tasks mention goph, they say what was first built.

Known limits, left as they are, beside those under Risks:

- A host certificate signed for a pattern is refused, though OpenSSH takes it. Accepting patterns would break nobody.
- A pattern in the known hosts file doesn't match an IPv6 address on a port other than 22, and a key on a line that has a
  pattern counts on any port. Both come from skeema/knownhosts, and the README says so.
- Only OpenSSH was tested. Another server may take shorter command lines, and may end the connection over a longer one.

Left for the dialer: deadlines on the connections from `DialContext`, and ending a read that's waiting when one is closed.
