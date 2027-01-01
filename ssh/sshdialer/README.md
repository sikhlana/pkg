# ssh/sshdialer

The ssh backend for [dialer](../../dialer/README.md): connects an app's clients through an SSH server, over one connection that all of a dialer's clients share and that the next dial makes again once it's lost. The connections it gives keep everything a driver relies on, deadlines included.

## Configuration

A dialer's ssh section is [sshclient](../sshclient/README.md)'s Config: the same keys, checks and files as for any other SSH client. Its README says how to list a server's host key and how to use an agent.

| Field | Type | Description |
|-------|------|-------------|
| addrs | list of strings | The SSH server's host:port addresses, tried in turn until one connects. Required. |
| user | string | The user to authenticate as. Required. It needs to be allowed to forward connections, and nothing else. |
| key | configvalue.Bytes | The private key in PEM, inline or a file: URI. Required unless agent_socket_path is set. |
| passphrase | configvalue.String | Opens an encrypted key, inline or a file: URI. |
| agent_socket_path | string | The Unix socket of an SSH agent. |
| known_hosts_file | string | The path of an OpenSSH known hosts file. Required unless insecure_ignore_host_key is on. |
| insecure_ignore_host_key | bool | Accepts any host key. For development only. |

```yaml
dialers:
  private:
    mode: ssh
    ssh:
      addrs: [bastion.example.com:22]
      user: tunnel
      key: file:///var/run/secrets/bastion/id_ed25519
      known_hosts_file: /etc/ssh/ssh_known_hosts
```

A problem is reported under its own key, such as `dialers.private.ssh.user`, by the first client that uses the dialer. The key and the known hosts file are read for each SSH connection, so a rotated one is used by the next, and not before.

The connect timeout and the keepalive interval aren't operator config: they're the developer's Settings, one set for all of the app's ssh dialers. A negative one fails startup, whether or not a dialer uses ssh.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Registers the ssh backend with dialer, as ssh for an entry's mode to select. Takes sshclient's Provider from the graph, so the app lists sshclient's Module too, and the app's *slog.Logger when it has one. |
| Settings | The developer settings of all the app's ssh dialers: sshclient's Settings, embedded. Zero fields mean sshclient's defaults. |
| WithSettings | Supplies the app's Settings. |
| AsSettings | Annotates a Settings value, or a constructor returning one, to provide the app's Settings. Panics on anything else. |
| New | Returns the Backend of a dialer, by its name, from its sshclient Config, the Settings and the Params, for dialer.New. Connects nothing. Fails with every problem with the Config, each under its key, and with the Settings'. |
| Params | New's input beside the dialer's own. |
| Params.Provider | sshclient's Provider, which connects to the server. |
| Params.Logger | Receives a record of each reconnect. Nil discards them. |
| Backend | A dialer's way out through an SSH server, as dialer's Backend. Safe for concurrent use. |
| Backend.Open | Connects to the SSH server, unless a dial has already. Proves that the server is there, is the one listed and lets the user in, and not that it forwards connections, which a server only says when it's asked for one. |
| Backend.DialContext | Opens a connection from the SSH server's side, where the host name is resolved, connecting to the server first when it has to. The connection keeps net.Conn's whole contract, reports the address dialled as its remote one, has a CloseWrite method as a TCP connection does, and has no socket of its own. |
| Backend.Close | Ends an attempt to connect, and the SSH connection with everything that goes through it, by the time its context ends. |

## Usage

### Standalone

Without fx, build a Backend for each dialer and give them to dialer.New:

```go
connect := sshclient.NewProvider(sshclient.ProviderParams{Logger: logger})

private, err := sshdialer.New("private", cfg, sshdialer.Settings{}, sshdialer.Params{Provider: connect, Logger: logger})
if err != nil {
	return err
}

dialers, err := dialer.New(dialer.Params{
	Lifecycle: lc,
	Backends:  map[string]dialer.Backend{"private": private},
})
```

### With fx

List the Module beside sshclient's and dialer's, and give the app's struct of backend sections an ssh field. Code that uses a client doesn't change: the client's own config names the dialer.

```go
type DialerBackends struct {
	SSH sshclient.Config `mapstructure:"ssh" validate:"-"`
}

fx.Options(
	sshclient.Module,
	dialer.Module,
	dialer.ProvideNative(),
	sshdialer.Module,
	sshdialer.WithSettings(sshdialer.Settings{
		Settings: sshclient.Settings{KeepAliveInterval: 5 * time.Second},
	}),
	dialer.ProvideConfig(func(c AppConfig) dialer.Config[DialerBackends] { return c.Dialers }),
)
```

With native listed too, `mode: native` in development connects directly with the same config. The Settings are optional.

### Losing the server

An SSH server that restarts ends every connection through it at once. To a client that's a network failure like any other: reads and writes fail with a `*net.OpError` that matches sshclient.ErrConnectionLost, and a write that failed before any of it was sent says so, which is what lets database/sql send the query again on a new connection. The next dial connects to the server again. Nothing reconnects in the background, and nothing waits between attempts: while the server is down each dial tries, and fails saying why, and how often to try is the client's own decision. Dials made at once share one attempt and its error.

**A server that vanishes without a word takes longer.** Nothing ends the connection until a keepalive goes unanswered, which is noticed within two KeepAliveIntervals: 30 seconds by default. Until then a dial waits for as long as its own client lets it, and so does whatever was under way. Set a shorter interval if that's too long. Keepalives share the connection with everything else on it, so an interval of a second or two can take a link that's only full for a dead one.

**Redis can still lose a command.** The connections have no socket, so [redisclient](../../redis/redisclient/README.md) checks an idle one by reading it, once it has been idle for a second. go-redis makes four attempts at a command, each of which can take another dead connection, so one command can fail for every four connections used within the last second before the loss. With TLS go-redis checks none, so there it's one for every four idle connections.

### Sharing one connection

Every client of a dialer goes through the same SSH connection, which is one TCP connection: a bulk transfer slows the others, and a loss ends them all. To keep two apart, define two dialers for the same server. Each has a connection of its own:

```yaml
dialers:
  private:
    mode: ssh
    ssh: &bastion
      addrs: [bastion.example.com:22]
      user: tunnel
      key: file:///var/run/secrets/bastion/id_ed25519
      known_hosts_file: /etc/ssh/ssh_known_hosts
  exports:
    mode: ssh
    ssh: *bastion
```

### Stopping

The dialer closes after the stop hooks of the clients that use it, so a client can finish its work first. But what was written just before the SSH connection closes can be lost on the server's side, unless the other side has answered it. Waiting a little, or for a round trip to the SSH server, doesn't cure it. So when something has to arrive before the app stops, have the client's stop hook wait for its answer: a database driver's commit does, and a message sent to a broker without a confirm doesn't.

### Logging

A dialer that connects again after a loss logs one record at Info, `ssh connection made again`, with its name as `dialer` and why the last connection ended as `error`. sshclient logs its own records, such as a keepalive that went unanswered, with the dialer's name as `client`. No record or error holds a key or a passphrase.
