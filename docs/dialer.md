# Dialer

[dialer/README.md](../dialer/README.md) says how an operator defines a dialer and how an app lists the ways out it may use, [ssh/sshdialer/README.md](../ssh/sshdialer/README.md) and [socks5/socks5dialer/README.md](../socks5/socks5dialer/README.md) how to configure those two, and [testing/dialertest/README.md](../testing/dialertest/README.md) how to prove one of your own. This page says why they make the promises they do. [docs/data-clients.md](./data-clients.md#connections-can-go-through-a-dialer) says what each database client does to follow one. The full discussion, with its measurements, is in the [add-dialer](../openspec/changes/archive/2027-01-02-add-dialer/design.md) change.

## The operator names the dialers

A client's `dialer` key names an entry under `dialers`, and unset means direct. One dialer for every client would send a public API's traffic through the database's bastion. A dialer's config inside each client would repeat the bastion's credentials, and open a connection to it per client.

Everywhere else operator config chooses only among names that code declares, so that what code looks up is always there. These names are the operator's own, because nothing in code looks a dialer up: only another config key does. Declaring them would make a new bastion wait for a release, for a name whose only reader is the operator. What the rule protects still holds. A reference to an entry that isn't there fails startup, naming the ones there are, and never falls back to a direct connection. What's lost is that a mistyped entry nobody uses goes unnoticed, and that costs nothing.

## A dialer connects on demand, and is proved at startup

Connecting in the start hook alone doesn't work, because some clients connect while the graph is being built: an AMQP connection does, and so does a pool with a minimum of idle connections. Connecting only on demand does work, but an HTTP client checks nothing at startup, so a broken bastion would show up with its first request, perhaps hours later. So a backend connects when a dial needs it to, and its `Open` proves, as the app starts, that it can. Every dialer asked for by then is opened at once, since connecting to one SSH server may take 10 seconds and the app's start hooks have 15 between them, and the first that fails ends the others.

Clients ask for their dialer in their constructors, so the dialers' hooks are registered before theirs. fx then starts the dialers first and stops them last, and a client's stop hook can still finish its work. That stops short of a message nobody answers. What's written to a tunnel just before its SSH connection closes can be lost, since the server answers the SSH client while the tunnel's data is still on its way, so not even a round trip before closing cures it. Waiting until each tunnel's far end has closed would, and would hold up every shutdown for servers that lose nothing by it.

## One SSH connection, made by whoever needs it

All of a dialer's connections share one SSH connection. The first dial to need it starts an attempt, and those that come meanwhile wait for the same one. The attempt belongs to none of them: it has a context of its own, which only closing the dialer ends, so a caller that gives up leaves it to the others. When it fails, everyone who waited gets the error, and the next dial starts afresh.

Nothing reconnects in the background, and nothing backs off. When to try again is each client's own decision, which it has made already for direct connections, and a dial that fails at once tells it more than one that's made to wait. Keys and known hosts are read for each attempt, so a rotated one needs no more than the next loss.

A dial can find the connection lost before anything else here knows, and then tries once more on a new one. Once, because a second loss within one dial means that the server is the problem. A reconnect logs one record, with why the last connection ended. Every other sign of a loss reaches only the clients that were using it, each of which takes it in its stride, and a bastion that drops every hour should show somewhere.

## What comes through SSH is wrapped

sshclient's connections refuse deadlines, and closing one leaves a waiting read where it was. Database drivers rely on both: Redis, MySQL and AMQP clients fail on their first use of such a connection, and a Postgres query whose context ends hangs. So each read and write runs in a goroutine, and the caller waits for that, its deadline or the close, whichever is first.

Three details matter to clients. What arrives after a deadline is kept for the next read, since redisclient and mysqlclient check an idle connection by reading it with a deadline a few milliseconds ahead. A write waits for its data to be handed over and returns the true count, so one on a connection that's already lost reports that nothing was sent, which is what lets `database/sql` send the query again. Only when a deadline passes with data on its way does that count as sent, as what a kernel has taken does, and a later write waits for it, so the stream is never out of order. And the remote address is the one dialled, because pgx stops a cancelled query by dialling it again: with the tunnel's own, which is zero, the query ran on and nothing said so.

Any failure but a normal end is a `*net.OpError`, as a TCP connection's is, with sshclient's error inside. Clients go by that type to decide what to retry.

A pipe or a loopback socket between the two would have given deadlines too, for a goroutine each way for the life of the connection, and would hide which side ended it. The wrapper costs a few microseconds per write, and up to 64 KiB of buffers per connection, made when first needed.

A SOCKS5 proxy's connections need none of this. They're the TCP connection to the proxy itself, socket included, and only the remote address is replaced.

## A suite proves what drivers rely on

A backend whose connections are almost right fails in production, in a driver, months later. `dialertest.Conformance` runs golang.org/x/net/nettest's cases over them, for deadlines and for reads, writes and a close at once, and adds what those leave out. Closing ends a waiting read and a waiting write, where nettest's own case would pass after a minute. A passed deadline gives `os.ErrDeadlineExceeded`, where nettest takes any error that calls itself a timeout, and a connection lost to a keep-alive does too. The remote address leads back. And a dial ends with its context, and holds up no other.

Every call to a backend has a limit, so one that never returns fails its case, and the rest still run. The suite needs a backend that reaches the test process, which an in-process server or proxy does, so proving one takes no container. There's no fake dialer: an app that needs one in a test registers a backend of a few lines.
