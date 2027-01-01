# Design

## Context

See proposal.md for why, and specs/ for the behaviour. What shapes the approach, read from the sources of the pinned versions
(go-redis 9.24.1, pgx 5.13.0, go-sql-driver 1.11.0, `golang.org/x/net` 0.64.0) and tried on 2027-01-01 through OpenSSH to
servers that only the SSH server could resolve:

- Every client can be given a dial function: `redis.UniversalOptions.Dialer`, pgx's `DialFunc`, go-sql-driver's `DialFunc`, the
  dial function amqpclient's own dialer calls, and `http.Transport.DialContext`.
- On what `sshclient.Client.DialContext` returns, Redis, MySQL and AMQP fail on their first use, since it refuses deadlines.
  Postgres connects, and a query whose context ends then hangs.
- pgx resolves the host itself before it calls `DialFunc`, so a name that exists only behind the tunnel fails.
- pgx stops a cancelled query on the server by dialling the connection's `RemoteAddr` again. With the tunnel's zero address
  that fails silently: the query was left running 3 times of 3, and 0 of 3 once the connection reported the address dialled. A
  SOCKS5 connection reports the proxy's address, which fails the same way.
- go-redis does no TLS when it has a `Dialer`: that function has to return the connection with its handshake done. It gives
  the function to cluster nodes and Sentinel too, and bounds it by its dial timeout. For its maintenance notifications it also
  looks the host up as a client is built, with the process's own resolver and for up to 2s, whatever the `Dialer`.
- go-redis retries a failed dial only when it's a `*net.OpError` whose operation is `dial`, and other failures only when they're an
  `io.EOF` or a `net.Error`. go-sql-driver lets `database/sql` retry a query on a dead connection only when the write reported
  that nothing was written.
- What's written to a tunnel just before its SSH connection closes can be lost. With a server streaming back meanwhile, OpenSSH
  lost 8 of 300 messages of 5 bytes and 134 of 300 of 200,000, and still 3 and 55 when the client first made a round trip.
- amqpclient connects as it's built, and a Redis or Postgres pool with `min_idle_conns` dials then too, so a dialer is needed
  before the app starts.
- `net.Conn` allows several reads and writes at once and a close during either. `golang.org/x/net/nettest.TestConn` checks
  that, and deadlines, in eleven cases.
- go-redis and go-sql-driver look at a pooled connection's socket before they reuse it, when it has one (`syscall.Conn`).
- cache already registers factories through the graph and hands each its section of the operator's config, in about 160 lines
  of reflection that nothing else can use.
- configloader takes a map's entries from the config file or the defaults, never from the environment alone. An entry the file
  names, even an empty one, can be filled from the environment.

## Goals / Non-Goals

**Goals:**

- One place that decides how a client reaches its server, chosen by the operator per client.
- Connections good enough that no driver can tell, with a suite that proves it for anyone's backend.
- No cost for an app that doesn't use it: no dependency it lacks today, and no change to how clients connect.

**Non-Goals:**

- Telemetry's exporters. OTLP over HTTP takes only a whole `http.Client`, which replaces the exporter's timeout and TLS
  handling, and OTLP over gRPC resolves names itself unless told not to. The dialer must then take nothing from telemetry, or
  the graph has a cycle. dialer itself takes only the lifecycle, and the ssh and socks5 backends a logger.
- A dialer over another dialer, and retries: clients have their own.
- Limits on connections. Each client's pool has its own.
- Spans and metrics. A client's own cover the dial, and nothing here does work between dials.

## Decisions

### 1. Dialers are named, and the operator names them

A client's `dialer` key names an entry under `dialers`; unset means direct. One dialer for every client, the first idea, would
send a public API's traffic through the database's bastion, and a dialer config inside each client would repeat the bastion's
credentials and open a connection per client.

The names are the operator's, with no declaration in code. The constitution says operator config chooses only among names code
declares, so that what code looks up is always there. Nothing in code looks a dialer up: only another config key does. Declaring
them would make a new bastion wait for a release, for a name whose only reader is the operator. What the rule protects still
holds, since a reference to an entry that isn't there fails startup, and never falls back to a direct connection. The exception
is written into the constitution with that reason:

> The exception is dialer's section, whose names are the operator's: only the operator's own config refers to them, so code has
> none to declare, and a client that names one that isn't there fails startup.

What's lost is that a mistyped entry nobody uses goes unnoticed, which costs nothing. Its `mode` is still checked.

### 2. Backends come from the graph, as cache's stores do

```go
type Config[S any] map[string]EntryConfig[S]

type EntryConfig[S any] struct {
	Mode     string `mapstructure:"mode"`
	Backends S      `mapstructure:",squash"`
}

type Backend interface {
	Open(ctx context.Context) error
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
	Close(ctx context.Context) error
}

func ProvideBackend(name string, constructor any, anns ...fx.Annotation) fx.Option
func ProvideNative() fx.Option
func ProvideConfig(constructor any, anns ...fx.Annotation) fx.Option
```

`Backend`'s godoc is the contract its authors keep, and dialertest checks what a test can see of it:

- building one opens nothing;
- `DialContext` is called from many goroutines, before, during and after `Open`. It makes whatever connection it needs, returns as
  soon as ctx ends, with an error matching ctx's, and leaves host names to the far side. One address that fails doesn't affect the
  next;
- what it returns keeps `net.Conn`'s own contract in full: deadlines, reads, writes and a close at once, and a close that ends a
  waiting call. Its `RemoteAddr`, dialled through the same backend, reaches the same server;
- `Open` proves that the way out works, and is called at most once, perhaps after a dial has connected already;
- `Close` is called once, whether or not `Open` was or succeeded, except in an app that fails before its dialers' turn to start. It
  ends an attempt to connect, and may end the connections still open. A dial after it fails.

`S` is the app's struct of sections, one field per backend, each tagged with the backend's name and `validate:"-"`, as
`cache.Config[S]` has for stores. `ProvideBackend`'s constructor returns a factory, `func(name string, section C) (Backend,
error)`, called once per dialer in use. The key is `mode`, as in lock, queue and broadcast, and the noun "backend", as in the
last two, which also carry traffic. `Module` registers nothing: `ProvideNative` is opt-in like everything else, since an app that
lists only `ssh` can leave `mode` out.

The factory checks its section with configvalidator and returns its errors as they are. dialer puts them under the
operator's key by validating them in place, so they read `dialers.private.ssh.user: fails required` and still match
sshclient's sentinels. The section's name in errors is `dialers`, as cache's is `cache`, whatever the app calls it.

`mode` is resolved for every entry as the app starts, with `fxwiring.Wiring.Choose`. A section is checked only when something
asks for its dialer, so an app's commands can share a config file whose dialers they don't all use.

### 3. The shared part of cache moves into fxwiring

dialer needs what cache does with reflection: checking a constructor's shape, registering its factory in a group, reading the
app's struct of sections, matching the two, and calling the factory. Copying it would leave two versions of the least obvious
code in the repo. It moves to `fxwiring`:

```go
func FactoriesOf[T any](w Wiring, noun string, duplicate error) Factories[T]
func (f Factories[T]) Provide(name string, constructor any, anns ...fx.Annotation) fx.Option
func (f Factories[T]) Index(registered []Factory[T], sections []Section) (map[string]Factory[T], error)
func (f Factories[T]) List(registered map[string]Factory[T]) string
func (f Factory[T]) Build(name string, sections []Section) (T, error)
func SectionsOf(v any, keyOf func(reflect.StructField) (string, bool)) []Section
```

A module collects what's registered with a struct tag of its own, `group:"<module>:<noun>::registered"`, such as
`group:"dialer:backend::registered"`, which `FactoriesOf`'s godoc and the README give. `Build` returns a factory's error as it is:
configvalidator can't re-key one that `fmt.Errorf` has wrapped. Cache puts its own words, "building cache instance", around it, as
now.

Tried on a copy of the repo: cache loses about 160 lines and no exported name, and the tests of cachetiered, rediscache and
fxwiring pass as they are. Two of cache's fail on the wording of an error, which the real change keeps. `keyOf` is
configvalidator's `KeySegment`, passed in so that fxwiring doesn't come to depend on the validator. Which stores are pinned
stays cache's own, in a group of names beside the factories.

`ProvideConfig`, about 40 lines in each, stays with each module: what it checks is the module's own generic type.

### 4. Clients import dialer

The constitution has a module declare the interfaces it consumes, and lets the app wire siblings together. The exception is a
contract module. dialer is one: its core is the contract between backends and clients, and an app that lists its Module should
have every client follow its `dialer` key with no wiring per client, which needs a type they share. The constitution names it
beside `codec`. Its dependencies are fx, configvalidator and fxwiring, which every client has.

Each client's `ProviderParams` gains `Dialers *dialer.Dialers`, optional, and its `Config` a `Dialer string`. Building a client
that names one asks `Dialers.Dialer(name)`, which works on a nil `*Dialers` and then fails with `ErrUnknownDialer`, so a client
needs no check of its own. The client reports it under its `dialer` key. With no name nothing in the client changes, down to the
driver's own dialling.

`Dialer(name)` returns a `*Dialer` with one method, `DialContext`. It marks the dialer as in use and builds its backend the
first time.

A failed dial comes back as a `*net.OpError`, operation `dial`, with the address and, inside, an error that names the dialer and
wraps the backend's. That's what a direct dial gives, and what go-redis goes by. `OpError` asks only the error directly inside it
whether it was a timeout, so that one answers for what it wraps. It's done here rather than asked of each backend, so an app's own
needs nothing for it.

Without fx, `New` takes the backends by the dialers' names and gives the same `*Dialers`:

```go
type Params struct {
	Lifecycle fx.Lifecycle
	Backends  map[string]Backend
}

func New(p Params) (*Dialers, error)
```

### 5. Connect on demand, prove at startup

A backend connects in `DialContext` when it has to. `Open` proves it works: for ssh that it connects, for socks5 that the
proxy accepts a connection, and for native nothing. `Dialers` opens every dialer asked for so far in its start hook, all at once,
since ssh allows 10s per address and the app's start hooks have 15s between them. Clients take `Dialers` in their constructors,
so its hook is registered before theirs: it starts first and stops last, and a client's stop hook can still finish its work.

That stops short of a message no one answers, such as MySQL's `COM_QUIT`, which can be lost over ssh as Context says. sshd
answers a round trip while a tunnel's data is still on its way, so one before closing doesn't cure it. Waiting for each tunnel's
far end to close would, and would hold up every shutdown for servers that lose nothing by it: they see the connection end. The
README says to wait for the answer to anything that has to arrive.

Waiting for the start hook to connect was the first idea and doesn't work: amqpclient connects while the graph is built.
Connecting only on demand would work, but an HTTP client's broken bastion would show up with its first request, perhaps hours
later. Named database clients ping at startup, so a dialer that proves itself is what the repo does elsewhere.

If one fails to open, `Dialers` closes all it built before it returns, since fx doesn't stop a hook whose start failed. A dialer
asked for after the app has started isn't proved; its first dial is the proof. A closed `Dialers` refuses to dial with
`ErrClosed`, and isn't opened again: clients don't survive a stop either.

### 6. One SSH connection per dialer, made by whoever needs it

`sshdialer` keeps the current `*sshclient.Client`, or the attempt to connect one, under a mutex. A dial takes the client, joins
the attempt, or starts one. The attempt has a context of its own, which closing the backend ends, so a caller that gives up
doesn't end it for the others. sshclient's connect timeout bounds each address. Nothing bounds reading the key and known hosts
files, so one on a file system that's stuck holds the attempt until it answers, and each dial leaves at its own deadline
meanwhile. Another attempt would wait for the same file. A failure goes to everyone who waited, and the next
dial starts afresh. There's no backoff: when to try again is each client's own decision, and a dial that
fails at once tells it more than one that's made to wait.

A goroutine waits for the client to end and forgets it. A dial can still find it lost first, through `ErrConnectionLost`, and
then tries once more on a new connection. Once, because a second loss within one dial means the server is the problem.

A reconnect logs one record at Info, with the dialer's name and why the last connection ended. sshclient already warns about an
unanswered keepalive and a skipped address, under the same name. Every other loss reaches only whichever clients were using the
connection, and a bastion that drops every hour should show somewhere.

The section is `sshclient.Config` itself, so an SSH server is configured in one way everywhere. The settings, `WithSettings` and
`AsSettings`, embed `sshclient.Settings` and apply to all the app's ssh dialers, as amqpqueue's do to its backend.

### 7. What ssh returns is wrapped

sshclient left deadlines, and ending a waiting read on close, to the dialer. The wrapper runs each inner read and write in a
goroutine and waits for it, the deadline or the close, whichever is first:

- a read asks for at most 32 KiB, and only when someone is waiting, so a slow reader still holds back its sender. What arrives
  after a deadline is kept for the next read;
- a write hands over a copy of at most 32 KiB, waits for it, and returns the count and error it gave. So a write on a connection
  that's already lost reports 0, which go-sql-driver needs to have the query retried. Only when a deadline passes with a chunk
  under way does that count as written, as what a kernel has taken does on a TCP connection. It goes on, a later write waits for
  it, and gets its failure, so the stream is never out of order;
- `Close` returns at once and ends whatever is waiting, a write included, which then reports what was sent before its last chunk;
- a failure other than a normal end is a `*net.OpError` around sshclient's, whose sentinels still match;
- `RemoteAddr` is the address dialled, as the client gave it. It resolves on the far side, which is where a second dial goes too;
- `CloseWrite` passes through, after the write under way.

A prototype passes `nettest.TestConn` three times over under `-race`, where the bare connection hangs, and the four drivers run
over it. It costs about 5 µs on a 32 KiB write over loopback that took 42, and up to 64 KiB of buffers per connection, made when
first needed.

Deadlines through `net.Pipe` or a loopback socket pair were considered. Both need a copying goroutine each way for the life of
the connection, and hide which side ended it. The wrapper stays in sshdialer: a command runner has no use for it.

### 8. socks5 through x/net

`golang.org/x/net/proxy` speaks SOCKS5, with a context, a user and password, and host names left to the proxy. It's maintained by
the Go team and httpclient's module has it already. It connects to the proxy through a dialer it's given, which keeps hold of the
`*net.TCPConn`. What's returned embeds that connection and replaces only `RemoteAddr`, so deadlines are the kernel's own and the
drivers' checks of an idle socket go on working.

The section holds `addr`, `user` and `password`, a configvalue read for every connection, as the database clients do. `Open`
makes a TCP connection to the proxy and closes it. Checking credentials would need a server to ask for.

It's a module of its own, `socks5/socks5dialer`, named like `redis/rediscache` and `ssh/sshdialer`. In `dialer` itself its tests
couldn't run `testing/dialertest`, which needs `dialer`.

### 9. Each client, where it differs

- **redisclient** does TLS after dialling: a clone of its config with the server name set to the host dialled, unless the config
  has one, as `tls.Dialer` does in go-redis and as amqpclient does. It also sets go-redis's endpoint type for maintenance
  notifications to none. That skips the lookup, and a server about to move then has the client reconnect to the address in its
  config rather than to one of the server's choosing, which the far side may not reach. Turning the notifications off would skip
  the lookup too, and lose the warning.
- **postgresclient** also replaces `LookupFunc` with one that returns the host as it is.
- **mysqlclient** and **amqpclient** only swap the dial function. Their own timeouts already bound it.
- **httpclient** wraps it in a context with its dial timeout, which `net.Dialer` applied until now. The keep-alive setting has no
  meaning through a dialer and the README says so. With a proxy too, net/http dials the proxy through `DialContext`, so the
  dialer carries the way to the proxy. Refusing the pair would rule out a proxy behind a bastion, which is a real setup.

### 10. The conformance suite

`testing/dialertest.Conformance(t, newBackend)` runs `nettest.TestConn` over the backend's connections, and the cases of the
dialertest spec. nettest gives each of its cases a minute before it ends a stuck one, so the suite closes the connections it
hands over after 10s, and fails the test itself when it has to. Two of nettest's cases would pass otherwise: one of them, on
closing, asserts nothing and counts on that minute running out. So closing also has a case of the suite's own, in which a
waiting read and a waiting write each end within a second. Its backend has to reach 127.0.0.1 of the test process, where the
suite listens; an in-process server or proxy does. There's no fake: a test that needs one registers a backend of a few
lines.

`dialer`'s native backend can't use the suite, since each module would need the other, so its tests call `nettest` directly.

### New dependencies

- `golang.org/x/net`: in socks5dialer, dialertest and dialer's tests. Already in the repo.
- `github.com/things-go/go-socks5` v0.1.4, in socks5dialer's tests alone: the proxy they dial through. It's MIT, actively
  maintained, and needs only testify and x/net. v0.1.5 came out a day before this was written, too soon to take. x/net's own test
  proxy is internal, and a proxy written for the test would share our misunderstandings of the protocol.

## Risks / Trade-offs

- [An SSH server that vanishes without a word] → sshclient's keepalive ends the connection within 30s by default. Until then dials
  fail at the client's own timeout. The interval is a setting, and the README says what it means.
- [Every client of a dialer shares one TCP connection, so a bulk transfer slows the others, and a loss ends them all] → Documented.
  Two entries for one server give two connections.
- [A pooled connection through SSH has no socket to check, so go-redis and go-sql-driver find out that it's dead by using it] →
  Its failure reads as a direct one's would, so they retry. `database/sql` ends up opening a new connection, so a query succeeds.
  go-redis makes four attempts, each of which can take another dead connection, so with a pool of idle ones the first few commands
  after a loss can fail. A direct client with TLS has the same gap, since go-redis checks only a bare socket. Documented for both
  redisclient and sshdialer.
- [A last message that no one answers can be lost as the app stops] → Documented, in sshdialer's README.
- [Moving cache's code could change cache] → Its tests and those of its layers run unchanged, error texts included.
- [A dialer named after a place, such as `bastion`, reads oddly once its mode is `native`] → The README names them after what
  they reach, such as `private`.
- [A command that lists fewer backends than the shared config file names fails to start] → As cache's does, and the README says so.

## Migration Plan

Four pull requests, in order, since a module can only require published versions of its siblings:

1. `fx/fxwiring` 0.2.0.
2. `dialer` 0.1.0 and `cache` 0.7.0, with the constitution's two sentences and `docs/config.md`.
3. `testing/dialertest` 0.1.0 and the five clients, with `dialer` 0.1.1, whose README then lists its test helper.
4. `ssh/sshdialer` 0.1.0 and `socks5/socks5dialer` 0.1.0, with `docs/dialer.md`, `dialer` 0.1.2 and `sshclient` 0.1.1, whose
   READMEs then link to them, and the archive.

`cmd/pkg` goes up by a patch in each, from 0.1.8 to 0.1.11, since each changes a README overview or adds a module.

Nothing changes for an app until its config sets `dialer`. Rolling back is removing that key. After the third, clients can use
native and an app's own backends; ssh and socks5 follow.

At archive, the rationale in Decisions 1, 5, 6, 7 and 10 moves to `docs/dialer.md`, Decision 3's to `docs/wiring.md`, and
`docs/ssh.md` points to the first for deadlines. Follow-ups: telemetry's exporters, and an SFTP module when one is needed.

## Decided during implementation

Task 1.2 moved a copy of cache onto fxwiring's factories. No test changed and every error cache words itself reads the same, but
two things will differ once task 2.1 moves cache itself, and both are meant to:

- Cache will read sections squashed through a pointer. Today it ignores them without a word and builds the store from a zero
  section, though configloader fills them. `SectionsOf` follows the pointer, as the fxwiring delta asks, so such a section reaches
  its store, and startup fails when no store takes it.
- An app with two mistakes at once may hear of them in another order. `Index` checks for duplicate stores and then the sections in
  one call, and cache checks for duplicate instances between the two today. So an app with a duplicate instance and a section no
  store takes hears of the section first.

Building dialer settled what the decisions above leave open:

- `Native` and `NewNative` are exported, beside `ProvideNative`. Every backend can be built directly, as the constitution asks, and
  an app that uses `New` without fx needs one to give it.
- `New` closes every backend it's given, including one nothing asked for. It can't tell whether such a backend holds anything, and
  nothing else would close it.
- The first dialer that fails to open ends the others' attempts, and startup names that one alone. A failure would otherwise wait
  for the slowest, and could be lost to the start hooks' own deadline.
- An app started again after it stopped fails with `ErrClosed` if its clients use a dialer, rather than start with dialers that
  refuse every dial.
- `ProvideConfig` fails startup when its constructor asks for something nothing provides. The Config is an optional input of
  `Module`'s, and fx gives an optional input whose constructor can't be called its zero value, as if it had never been given. The
  app would start with no dialers, and no word of why.
- `ErrUnknownDialer`'s text says where to look. The same rule of fx's leaves a client listed before `dialer.Module` with a nil
  `*Dialers` when a backend's input is missing, and one that asks before `ProvideConfig`'s own check with no Config. "None defined"
  would send the reader to a config file that's right. So with no `*Dialers` the error names the Module and its backends' inputs,
  with no Config `ProvideConfig` and its constructor's, and only a Config with no entries reads "none defined".
- A backend that connected while the app was built isn't closed when the app fails before the dialers' start hook, because a later
  constructor or an earlier hook failed. fx stops only the hooks that started. The process is on its way out by then, so `Backend`'s
  contract says so, and nothing more is done.
