# socks5/socks5dialer

The socks5 backend for [dialer](../../dialer/README.md): connects an app's clients through a SOCKS5 proxy, such as a VPN's sidecar or an egress proxy. The proxy resolves host names, and a rotated password is read without a restart.

## Configuration

A dialer's socks5 section is a Config: the proxy, and the credentials it knows the app by.

| Field | Type | Description |
|-------|------|-------------|
| addr | string | The proxy's host:port address, an IPv6 host in brackets. The process resolves this host itself. Required. |
| user | string | The user to authenticate as, of at most 255 bytes. Unset offers the proxy no credentials, and a proxy that asks for some refuses. |
| password | configvalue.String | The user's password, of 1 to 255 bytes, inline or a file: URI. Needs user. Unset sends an empty one, for a proxy that goes by the user alone. |

```yaml
dialers:
  private:
    mode: socks5
    socks5:
      addr: 127.0.0.1:1055
```

Every problem is reported at once, each under its own key, such as `dialers.private.socks5.addr`, by the first client that uses the dialer. The password is opened then too, and a file that can't be read, or a password that's empty or too long, is a problem under password.

**A rotated password is used without a restart.** Its file is checked as a connection is made, when 30 seconds have passed since it last was, and the last good password is kept while the file can't be read, is empty, as one is while it's being replaced, or holds more than 255 bytes. A record at Warn says so. Connections that are already open aren't touched.

**SOCKS5 encrypts nothing**, the password included. Keep the proxy on the same host or a network you trust, and use TLS to the server behind it.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Registers the socks5 backend with dialer, as socks5 for an entry's mode to select. Takes the app's *slog.Logger when it has one. |
| Config | The proxy a dialer goes through, and the credentials it offers. Its fields carry no validate tags, so Config.Validate always runs and reports every problem together. |
| Config.Validate | Returns every problem with the Config, each under its key, as listed under Configuration. Reads no files. |
| New | Returns the Backend of a dialer, by its name, from its Config and the Params, for dialer.New. Connects nothing. Fails with every problem with the Config, each under its key, and then for a password file that can't be read or a password that's empty or too long. |
| Params | New's input beside the dialer's own. |
| Params.Logger | Receives the password's records, when it's loaded and rotates. Nil discards them. |
| Backend | A dialer's way out through a SOCKS5 proxy, as dialer's Backend. Safe for concurrent use. |
| Backend.Open | Opens a connection to the proxy and closes it. |
| Backend.DialContext | Opens a connection through the proxy, which resolves the host name. Returns the TCP connection to the proxy, socket included, reporting the address dialled as its remote one. |
| Backend.Close | Ends every dial under way, and leaves the connections already made to their users. |
| ErrInvalidAddress | An addr that isn't a non-empty host, an IPv6 one in brackets, and a port from 1 to 65535. |
| ErrUserTooLong | A user of more than 255 bytes, which is all SOCKS5 has room for. |
| ErrInvalidPassword | A password that's empty or of more than 255 bytes, which SOCKS5 doesn't allow. Fails building a dialer, under password, and keeps the last good one when a file rotates to it. Never says what it was, or how long. |
| ErrPasswordWithoutUser | A password with no user. |

## Usage

### Standalone

Without fx, build a Backend for each dialer and give them to dialer.New:

```go
private, err := socks5dialer.New("private", socks5dialer.Config{Addr: "127.0.0.1:1055"}, socks5dialer.Params{Logger: logger})
if err != nil {
	return err
}

dialers, err := dialer.New(dialer.Params{
	Lifecycle: lc,
	Backends:  map[string]dialer.Backend{"private": private},
})
```

### With fx

List the Module beside dialer's, and give the app's struct of backend sections a socks5 field. Code that uses a client doesn't change: the client's own config names the dialer.

```go
type DialerBackends struct {
	SOCKS5 socks5dialer.Config `mapstructure:"socks5" validate:"-"`
}

fx.Options(
	dialer.Module,
	dialer.ProvideNative(),
	socks5dialer.Module,
	dialer.ProvideConfig(func(c AppConfig) dialer.Config[DialerBackends] { return c.Dialers }),
)
```

With native listed too, `mode: native` in development connects directly with the same config.

### Through a VPN's sidecar

A VPN client that runs beside the app and offers a SOCKS5 proxy needs no privileges and no network device. Tailscale's does, in a container of the same pod:

```yaml
initContainers:
  - name: tailscale
    image: tailscale/tailscale
    restartPolicy: Always
    env:
      - name: TS_SOCKS5_SERVER
        value: 127.0.0.1:1055
      - name: TS_AUTHKEY
        valueFrom:
          secretKeyRef: {name: tailscale, key: authkey}
containers:
  - name: app
    image: registry.example.com/my-svc
```

The app's dialer then names `127.0.0.1:1055`, as above, and a client reaches `db` by the name the VPN gives it.

**Have the app wait for the proxy**, since one whose proxy isn't there fails to start. An init container with `restartPolicy: Always` starts first and keeps running beside the app, but it counts as started once its process runs, not once the proxy listens. So give it a startup probe too, which the app's container then waits for. The probe has to be an exec one, which runs inside the sidecar's own container: the proxy listens on loopback only, and a tcpSocket probe connects from outside the pod.

### What startup proves

An app whose clients use the dialer opens a connection to the proxy as it starts, and closes it. So a proxy that isn't there fails startup, naming the dialer and the proxy's address. A wrong password doesn't, nor does a server the proxy can't reach: a proxy checks credentials, and says what it allows, only when it's asked for a connection to somewhere. A database client, which pings as the app starts, finds both then.

### Errors

A refusal names the proxy, the address and the proxy's reason, inside the error dialer gives every failed dial:

```text
dial tcp db.internal:5432: dialer private: socks connect tcp 127.0.0.1:1055->db.internal:5432: unknown error connection not allowed by ruleset
```

"Unknown error" is golang.org/x/net's wording for any refusal. The proxy's own log usually says more. No error or record holds the password.
