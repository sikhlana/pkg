# ssh/sshclient

Connects to SSH servers with their host keys checked, runs commands on them with every argument quoted, and opens network connections through them. Built on golang.org/x/crypto/ssh: connecting is bounded from the first packet to the last, a cancelled command is asked to stop, keepalives notice a dead connection, and rotated keys and known hosts are read for every new one.

## Configuration

One Config per server. configloader validates it when it loads it; the Provider validates the Config it's handed too. The files it names are read for each connection, never when the config loads, so a rotated one is picked up by the next connection without a restart.

| Field | Type | Description |
|-------|------|-------------|
| addrs | list of strings | The server's host:port addresses, an IPv6 host in brackets, tried in turn until one connects. There's no default port. The host key is looked up under the address as it's written here. Required. |
| user | string | The user the client authenticates as. Required. |
| key | configvalue.Bytes | The private key in PEM, inline or a file: URI. Required unless agent_socket_path is set. With both, it's offered before the agent's keys. |
| passphrase | configvalue.String | Opens an encrypted key, inline or a file: URI. Needs key. |
| agent_socket_path | string | The Unix socket of an SSH agent. An agent that can't be reached, or doesn't list its keys in time, fails connecting even when there's a key. |
| known_hosts_file | string | The path of an OpenSSH known hosts file. Required unless insecure_ignore_host_key is on. ~ isn't expanded, and there's no default path. |
| insecure_ignore_host_key | bool | Accepts any host key. For development only, see below. Defaults to false. |

Every problem is reported at once, each under its own key: no addresses; an address that isn't a non-empty host and a port from 1 to 65535, under addrs[i] with ErrInvalidAddress; no user; neither a key nor an agent, under key with ErrNoCredentials; a passphrase without a key, with ErrPassphraseWithoutKey; and no known hosts file, or one beside insecure_ignore_host_key, which would leave it unread, with ErrKnownHostsUnused.

```toml
[deploy.host]
addrs = ["build-host.internal:22"]
user = "deploy"
key = "file:///var/run/secrets/deploy/id_ed25519"
known_hosts_file = "/etc/ssh/ssh_known_hosts"
```

The connect timeout and the keepalive interval aren't operator config: they're the developer's Settings, beside the Config in the client's Spec.

### Listing servers

A known hosts file has a line per host key. To trust many hosts at once, sign their host keys with a certificate authority and list that instead, for every host a pattern matches:

```text
@cert-authority *.internal ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA...
```

Each certificate has to name its exact host: one signed for a pattern, with `ssh-keygen -n '*.internal'`, is refused with `principal "db.internal" not in the set of valid principals`, though OpenSSH accepts it.

Otherwise `ssh-keyscan build-host.internal` prints a host's lines, to be compared with the host's own keys before they're trusted. One listed type is enough: the client asks the server for a key of a type that's listed. When the file also trusts an authority for the address, it asks for a certificate first, and checks that and the key it certifies, not the server's keys of other types, as OpenSSH does.

- **A port other than 22 is part of the name.** Get such a line with `ssh-keyscan -p 2222 build-host.internal`, which writes it as `[build-host.internal]:2222`. A key listed for the host on port 22 alone is refused on another port, where OpenSSH would accept it. A pattern with a `*` and no port, as above, matches any port, unless the file also lists the host with that port. It never matches an IPv6 address on a port other than 22: list one with its port, as `[fd00::10]:2222`. On a line that has such a pattern, the key counts on any port for every name listed, as it does with OpenSSH.
- **A line that doesn't parse is skipped without a word**, a mistyped `@revoked` among them, unless no line in the file parses. Check a revocation by connecting to a host it covers.
- **SHA-1 signatures are refused**, from a server and in a host certificate alike.
- **A certificate that isn't accepted doesn't stop a listed key.** A server whose own key is listed is trusted though its certificate has expired, is for another name or is from an authority that isn't listed. A revoked key or authority is refused first.

insecure_ignore_host_key turns the check off, so whoever answers at the address gets the connection. It's for development, against a host that's created anew each time, and each connection logs a warning.

### Using an SSH agent

The module never reads SSH_AUTH_SOCK itself. An operator whose agent it names passes it on through the app's own variable:

```sh
MY_SVC_DEPLOY_HOST_AGENT_SOCKET_PATH="$SSH_AUTH_SOCK" my-svc deploy
```

A key the agent can't sign with, such as one on a token that's been unplugged, is passed over for the next. When no key works, the error says which couldn't sign and why.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides the Provider, over the app's *slog.Logger when it has one. Connects nothing and registers no hook. |
| Provider | Connects to a server from a Spec and any Options, and returns the Client, connected. Validates the Spec's Config, then checks its Settings, naming each problem's field path. Reads the key and the known hosts file before it dials, then tries the addresses in turn; the error when none connects names each with its own cause. The context ends connecting at once, whatever the files or the server are doing, and has no say over the connected client. |
| ProviderParams | NewProvider's input: an optional Logger. |
| ProviderParams.Logger | Receives the clients' records. Nil discards them. |
| NewProvider | Returns a Provider whose clients log through ProviderParams.Logger. |
| Option | A per-call option of a Provider. A nil one is skipped. |
| WithName | Names the client: every record about it carries the name as client. |
| WithDialContext | Makes a function open the connection to the server, in place of a net.Dialer, such as another client's DialContext. The connect timeout bounds it, and the host key is still checked against the configured address. A nil one leaves the net.Dialer. |
| Spec | What a client is built from: the operator's Config and the developer's Settings, embedded. |
| Spec.Config | The client's operator settings. |
| Settings | A client's developer settings, the same in every environment. Each zero field means its default, and a negative one fails connecting, naming its field path. |
| Settings.ConnectTimeout | Bounds each attempt to connect to an address as a whole: the connection, the SSH handshake, and authentication with any wait for the agent. Zero means DefaultConnectTimeout. |
| Settings.KeepAliveInterval | How often the client asks the server for a sign of life, and how long it waits for one, so a dead connection is noticed within two. Zero means DefaultKeepAliveInterval. Keepalives can't be turned off. |
| Config | A client's operator settings. Its fields carry no validate tags, so Config.Validate always runs and reports every problem together. |
| Config.Validate | Returns every problem with the Config, each under its key, as listed under Configuration. Reads no files. |
| Client | One connection to a server, safe for concurrent use. It never reconnects, and the caller closes it. |
| Client.Run | Runs a command in a session of its own and waits for it, quoting each argument. Its error names the program and never the arguments. With WithStdout or WithStderr it costs one more round trip, to be sure no output was lost with the connection. |
| Client.DialContext | Opens a TCP connection from the server's side, where the host name is resolved. The context bounds opening it, not its use. A read on it returns io.EOF only when the other side ended the stream, and fails with ErrConnectionLost or ErrClosed when the client ended first. A write once the other side has closed it fails with syscall.EPIPE. |
| Client.Wait | Waits until the client ends: nil once the caller has closed it, and ErrConnectionLost with the cause when the connection was lost first. |
| Client.Close | Ends the client at once, waits until the server has handled the signal to stop the commands that were running or just cancelled, then closes the connection. Takes up to 2 seconds when the server isn't answering. Always returns nil, and does nothing to a client whose connection was lost. |
| Client.SSH | Returns the golang.org/x/crypto/ssh client under this one, for what this one doesn't do. |
| RunOption | An option of one Client.Run. A nil one is skipped. |
| WithStdin | Gives the command a reader as its standard input. Without it, the input is empty. |
| WithStdout | Writes the command's output to a writer. Without it, the output is discarded. |
| WithStderr | Writes the command's errors to a writer, which may be WithStdout's too. Without it, the error of a command that fails ends with the last 4 KiB of them. |
| DefaultConnectTimeout | 10s, used when Settings.ConnectTimeout is zero. |
| DefaultKeepAliveInterval | 15s, used when Settings.KeepAliveInterval is zero. |
| ErrInvalidAddress | An address in the config that isn't a non-empty host, an IPv6 one in brackets, and a port from 1 to 65535. Client.DialContext returns it too, for a host name with a NUL byte or of more than 255 bytes. A server would end the whole connection over either, so nothing is sent. |
| ErrNoCredentials | Neither a key nor an agent. |
| ErrPassphraseWithoutKey | A passphrase with no key to open. |
| ErrKnownHostsUnused | A known hosts file that insecure_ignore_host_key would leave unread. |
| ErrPassphraseRequired | An encrypted key with no passphrase. |
| ErrWrongPassphrase | A passphrase that doesn't open the key. |
| ErrPassphraseUnused | A passphrase for a key that isn't encrypted. |
| ErrInvalidKey | A key that isn't a PEM private key, or whose type or encryption isn't supported, such as one made with ssh-keygen -Z aes256-gcm@openssh.com. |
| ErrHostKeyUnknown | An address the known hosts file has no entry for. The server isn't dialled. |
| ErrHostKeyChanged | A server whose key, or whose certificate's authority, isn't among those listed for its address. |
| ErrHostKeyRevoked | A server whose key, or whose certificate's authority, is listed as revoked. |
| ErrNoHostKeyAlgorithm | A server that can't prove a listed key securely: it has none of a listed type, or it or its authority signs with SHA-1. |
| ErrConnectionLost | A client whose keepalive went unanswered, or whose connection the network or the server ended. |
| ErrClosed | A client used after its caller closed it, by something whose context hasn't ended. |
| ErrNoCommand | A command with no arguments at all. |
| ErrInvalidCommand | A command that can't be sent, with a NUL byte in an argument or a quoted line of more than 256,000 bytes. A server would end the whole connection over either, so nothing is sent. |
| ErrCommandRefused | A command the server refused to start, or refused a session for, as one that allows only tunnels does. A server whose sessions are all in use answers the same way. |

## Usage

### Standalone

Connect through a Provider, and close the client when you're done with it:

```go
connect := sshclient.NewProvider(sshclient.ProviderParams{Logger: logger})

client, err := connect(ctx, sshclient.Spec{
	Config: sshclient.Config{
		Addrs:          []string{"build-host.internal:22"},
		User:           "deploy",
		Key:            configvalue.Literal(key),
		KnownHostsFile: "/etc/ssh/ssh_known_hosts",
	},
	Settings: sshclient.Settings{ConnectTimeout: 5 * time.Second},
}, sshclient.WithName("build-host"))
if err != nil {
	return err
}
defer client.Close()

var out bytes.Buffer

err = client.Run(ctx, []string{"echo", "it's $HOME"}, sshclient.WithStdout(&out))
```

The program gets `it's $HOME` as it's written. To have the server's shell expand something, run the shell: `[]string{"sh", "-c", "ls /srv/*.log"}`.

### With fx

The app lists `sshclient.Module` once, and whatever connects takes the Provider and the Config of its host. Hosts are chosen while the app runs, so there's no client in the graph and no hook that closes one:

```go
// Config is the deploy module's operator config.
type Config struct {
	Host sshclient.Config `mapstructure:"host"`
}

// Params is New's input.
type Params struct {
	fx.In

	Config  Config
	Connect sshclient.Provider
}

func New(p Params) *Deployer {
	return &Deployer{host: p.Config.Host, connect: p.Connect}
}

func (d *Deployer) Deploy(ctx context.Context, release string) error {
	client, err := d.connect(ctx, sshclient.Spec{Config: d.host}, sshclient.WithName("deploy"))
	if err != nil {
		return err
	}
	defer client.Close()

	return client.Run(ctx, []string{"/srv/app/bin/deploy", release})
}
```

### A host behind a bastion

A client opens connections from its server's side, so it can carry the next one. Each host has its own Config, and its host key is checked under its own name:

```go
bastion, err := connect(ctx, sshclient.Spec{Config: cfg.Bastion}, sshclient.WithName("bastion"))
if err != nil {
	return err
}
defer bastion.Close()

host, err := connect(ctx, sshclient.Spec{Config: cfg.Host}, sshclient.WithDialContext(bastion.DialContext))
if err != nil {
	return err
}
defer host.Close()
```

**The connections say when they were cut short.** A read ends normally only when the other side ended the stream. When the client was lost or closed first, reads return what had arrived, then ErrConnectionLost or ErrClosed, and writes fail with the same. Telling the two apart costs a round trip at the end of each stream.

**The connections refuse deadlines.** Setting one on a connection DialContext returned fails, and database drivers and net/http's timeouts rely on them. Its addresses are zero. Closing it returns at once and ends a write that's blocked, whatever the link to the server is doing, but a read that's waiting on it ends only when the server answers or the client's connection has closed, which after Client.Close can take as long as that does. For whatever needs deadlines, use [ssh/sshdialer](../sshdialer/README.md), whose connections take them.

**Closing the client right after a write can lose the end of it.** When it has to arrive, call CloseWrite on the connection and read it to its end before you close the client.

### Telling host key failures apart

```go
_, err := connect(ctx, spec)

switch {
case errors.Is(err, sshclient.ErrHostKeyChanged), errors.Is(err, sshclient.ErrHostKeyRevoked):
	// Stop: the server was reinstalled, or something else is answering in its place.
case errors.Is(err, sshclient.ErrHostKeyUnknown):
	// Add the host to the known hosts file, once its key has been compared with the host's own.
case errors.Is(err, sshclient.ErrNoHostKeyAlgorithm):
	// List a key of a type the server has. The error names the types on each side.
}
```

With several addresses, the error joins every address's failure, so more than one case can match. Another refusal, such as an expired host certificate, matches none of them and says what's wrong.

### Running commands

A program that fails returns an error matching `*ssh.ExitError`, with its status:

```go
err := client.Run(ctx, []string{"sh", "-c", "echo no space left >&2; exit 3"})

if exit, ok := errors.AsType[*ssh.ExitError](err); ok {
	fmt.Println(exit.ExitStatus()) // 3
}

// err is "running sh: Process exited with status 3: no space left".
```

The error never holds the arguments, which may be secrets. What the program itself writes to its errors can repeat them, and ends up in the error when there's no WithStderr.

To log a command's output line by line, give it one of [log](../../log/README.md)'s writers:

```go
out := log.NewWriter(ctx, slog.LevelInfo, logger)
defer out.Close()

err := client.Run(ctx, []string{"/srv/app/bin/migrate"}, sshclient.WithStdout(out), sshclient.WithStderr(out))
```

When the context ends or a writer fails, Run sends the program SIGTERM, closes its session and returns, without waiting for the server. What to know about that, and about the server:

- **Arguments are quoted for a POSIX shell.** For a user whose shell isn't one, such as fish or PowerShell, quote the line yourself and run it on a session of the client SSH returns.
- **Closing the client right after a cancel is fine.** Close waits until the server has handled the signal, for up to 2 seconds when it isn't answering.
- **A command line has a limit.** Many servers take no more than 128 KiB for one, which fails in their shell, and Run sends none over 256,000 bytes. That one is OpenSSH's: a server needn't take more than 35,000 (RFC 4253), and another may end the whole connection over a longer line. Give a program more on its standard input, which has no such limit, such as a script to `sh -s`.
- **A program that ignores SIGTERM runs on**, and OpenSSH holds its session until it exits. Those count towards the server's MaxSessions, 10 by default, and once they fill it every command fails with ErrCommandRefused until one exits or the client connects again. Wrap such a program in `timeout`.
- **A command can be cancelled too soon to stop.** One cancelled in its first milliseconds on a busy server can miss the signal and run on.
- **The signal waits for the server to say it started the command**, so a server that never answers keeps a cancelled command's session open until it does or the client ends.
- **OpenSSH passes no signal to a forced command**, one set by ForceCommand or by an authorized key's `command=`, so it runs on after a cancel too.
- **A forced command sees every word in quotes**, the program's name too. One that parses SSH_ORIGINAL_COMMAND itself, as git hosts do, may not take that: send such a line on a session of the client SSH returns.
- **A writer that blocks holds Run up**, even after the context has ended, since Run promises not to touch a writer once it has returned. It doesn't hold up the other stream's, until 2 MiB of the program's output is waiting, which both share.
- **A reader that blocks doesn't**, but one read already under way outlives Run, and what it takes is lost. Nothing else is read after Run returns. Give another attempt a reader of its own, rather than the same one rewound.
- **A program the signal doesn't stop sees its input end** when Run closes its session, as if it had all arrived. That goes for a forced command, and for one that ignores SIGTERM or was cancelled too soon. Where a part would do harm, have the program check what it got, by its length or a checksum, before using it.
- **A program can't tell a reader that failed from one that ended.** Run returns the reader's error, but the program may have taken what it got for the whole: a script given to `sh -s` can run in part.

### What the client doesn't do

SSH returns the golang.org/x/crypto/ssh client under this one, over the same connection. To copy files, put a [filesystem](../../filesystem/README.md) disk on the server with [sshfilesystem](../sshfilesystem/README.md), or use an SFTP library that takes the client, such as [pkg/sftp](https://github.com/pkg/sftp). The x/crypto client's own sessions run a line exactly as it's written:

```go
session, err := client.SSH().NewSession()
if err != nil {
	return err
}
defer session.Close()

err = session.Run("git-upload-pack 'team/app.git'")
```

Those sessions take no context. Closing one, or the client, ends it, but a program run this way isn't asked to stop.

### When the connection ends

A Client is one connection and never reconnects. When its server stops answering, or the connection drops, whatever is using it fails with ErrConnectionLost, and so does Wait, so whoever keeps a client for long can watch it:

```go
if err := client.Wait(); err != nil {
	// Lost, and err says why. Connect again for another.
}
```

A client that runs through another is lost when that one ends. The error then matches why that one ended too, ErrClosed included, so check for ErrConnectionLost first.

Keepalives share the connection with everything else on it, so a link so full that no answer comes back within an interval counts as lost.

### Logging

Three things are logged, all at Warn, each with the address as `addr` and the client's name as `client`: `ssh address skipped`, for each address that failed before one connected; `ssh host key not checked`, for each connection with insecure_ignore_host_key on; and `ssh connection lost`, when a keepalive goes unanswered. A connection lost any other way is reported to whoever is using it, and not logged.

### Out of scope

Reconnecting, sharing a connection between callers and named clients in the fx graph; password and keyboard-interactive authentication; ssh_config files and ProxyJump chains in config; adding hosts to a known hosts file; and terminals and remote environment variables.
