# Design

## Context

See proposal.md for why, and specs/ for the behaviour. The scope and the main choices were settled with Saif in explore
on 2026-12-31. What shapes the approach, read from the sources of goph v1.5.2, `golang.org/x/crypto` v0.61.0,
skeema/knownhosts v1.3.3 and shellescape v1.6.1:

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
- `insecure_ignore_host_key` is Saif's choice. Without it, a tool whose internal hosts are in no file would keep its own
  SSH code. `@cert-authority` is the way to list many hosts at once, and the README says so first.

`Settings` holds `ConnectTimeout` (`DefaultConnectTimeout`, 10s, as the data clients have) and `KeepAliveInterval`
(`DefaultKeepAliveInterval`, 15s), both `validate:"gte=0"`. There's no reload interval, because nothing is held between
connections: each call reads the files.

### 3. One attempt per address, bounded as a whole

The key and the known hosts are read once per Provider call, before anything is dialled, so a missing file fails fast.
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

OpenSSH's own agent waits for a person's confirmation inside its request handler, so it can't answer the next attempt's
connection either. Listing then runs out of time and ends the call. That's bounded and it's the truth, so it stays, but
the error keeps the failures of the addresses before it.

An error for a context that ended matches both the context's error and its cause, here, in `Run` and in `DialContext`.
Returning `context.Cause` alone wouldn't match `context.Canceled` for a caller that set a cause, as cli and queue do,
and x/crypto's `DialContext` returns the context's error without the cause.

### 4. Authentication as one method

The signers go into one `ssh.PublicKeys`: the key's first, then the agent's. That works around x/crypto's one try per
method name, and puts the configured key first, since servers cut a client off after a few failures and an agent may
hold many keys.

An agent that can't be reached fails the call even when there's a key. It was configured, and carrying on without it
turns up later as an unexplained refusal.

The key goes through `configvalue.Open`, so its errors name the file and never its contents. A parse error is replaced,
never wrapped, so nothing depends on what the parser quotes:

- `ErrPassphraseRequired`: the key is encrypted and there's no passphrase;
- `ErrWrongPassphrase`: the passphrase doesn't open it;
- `ErrPassphraseUnused`: the key isn't encrypted, found by parsing it again without the passphrase;
- `ErrInvalidKey`: anything else.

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
- passes a zero TCP address as the remote one. The check goes by name, but x/crypto parses the address first, and a
  supplied connection's may not be a host and a port.

Checking against the entries also keeps the port strict when a pattern does match the address: a key listed for that host
on port 22 alone is refused on another, where OpenSSH would fall back to it. The README gives `ssh-keyscan -p` for that.

One behaviour comes from x/crypto and is documented rather than changed: a line that doesn't parse is skipped, a mistyped
`@revoked` among them, unless no line parses.

Saif chose to export the unknown, changed and revoked sentinels. x/crypto's own error stays matchable in each where it
has one. Other refusals, such as an expired certificate, carry x/crypto's message alone.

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
first, and the dialer will do that by name.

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

Copying files isn't a guarantee of this module, as Saif decided: goph's helpers take no context and write straight to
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
connection could explain, `ExitMissingError` from a command or anything but an `OpenChannelError` from opening or
starting, is checked first: the client sends a keepalive request, and the first of these decides.

- It's answered: the failure was the operation's own, and is returned as such.
- It fails: the client ends with `ErrConnectionLost`, and that's returned.
- The context ends: its error and cause are returned, and the client is left alone. Others share it, and a slow answer
  isn't a lost connection; the keepalive decides that on its own schedule.
- The client ends: its reason is returned.

The check costs a round trip, and only when something has already failed. Waiting a moment for the client's end instead
would be a guess at how long that takes.

x/crypto's client is safe for concurrent use, sessions included, and ours adds only the end and the keepalive, so
`Client` is too.

### 8. Running a command

`Run` quotes with `shellescape.QuoteCommand` and runs the line on a session of its own, not through goph's `Cmd`. One
goroutine opens the session, sets its streams from `WithStdin`, `WithStdout` and `WithStderr`, starts the command and
waits for it. `Run` waits for the first of:

- that goroutine's result;
- the context ending;
- the client ending (Decision 7);
- one of the caller's writers failing.

For the last three it starts another goroutine that sends SIGTERM and closes the session, or closes it as soon as it
opens, and returns without waiting for it, since both can block on a connection that isn't moving. x/crypto stops
reading when a writer fails, and the program would then block on a full window until the context ended.

To keep the promise about the caller's writers, both are wrapped, sharing one mutex, a closed flag and the first write
error. `Run` closes them before it returns, which waits for a write in progress and drops later ones. The shared mutex
also makes one writer given for both safe, as `os/exec` does.

SIGTERM rather than goph's SIGINT, because it's the polite request to stop that a program without a terminal expects.
Neither it nor closing the session kills a program that ignores it. Until such a program exits, OpenSSH holds its
session, and with it the client's goroutines and one of the server's `MaxSessions`. The README says so.

Two calls into the caller's code can't be interrupted, and the README names both. A write that never returns holds
`Run`, as the promise needs it to. A `Read` on standard input doesn't: x/crypto leaves that goroutine behind, so it
outlives `Run` and may take one more read's worth of the caller's input.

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

One goroutine per client sends `keepalive@openssh.com` as a global request every interval, each send in a goroutine of
its own because it blocks. When an interval passes with no answer it logs a warning, ends the client with
`ErrConnectionLost`, then closes the connection, in that order, since closing may block. Any answer counts, a refusal
included, which is how servers answer a request they don't know. The goroutine ends with the client.

One interval both spaces and bounds the requests, so a dead link is noticed within two. OpenSSH's separate count was left
out until someone needs it.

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

At archive, the rationale in Decisions 3 to 8 moves to `docs/ssh.md`.
