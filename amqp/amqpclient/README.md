# amqp/amqpclient

AMQP 0-9-1 connections for an fx app, as [go-rabbitmq](https://github.com/wagslane/go-rabbitmq)'s `*rabbitmq.Conn`, so the publishers and consumers built on them recover their channels, confirms and consumers when the connection drops. An app declares its connections once, by name, and each is built only where it's injected, connected as it's built and closed when the app stops; a connection built by hand through the Provider belongs to its caller. Settings come from separate config fields rather than a URL, the addresses are tried in turn, the connection reconnects on its own with backoff, the password is re-read on every connect, and TLS through [tls/tlsconfig](../../tls/tlsconfig/README.md) verifies each broker under its own name.

## Configuration

One Config per connection, as separate fields: there's no URL. configloader validates it when it loads it; the Provider validates the Config it's handed too.

| Field | Type | Description |
|-------|------|-------------|
| addrs | list of strings | The brokers' host:port addresses, an IPv6 host in brackets, tried in turn on every connect and reconnect until one accepts. There's no default port. Required. |
| user | string | The user the connection authenticates as. Required. |
| password | configvalue.String | The user's password, or a file: URI. Re-read on every connect, so a rotated file is picked up by the next connection made after the reload interval. Optional: unset authenticates with amqp091's default password, guest. |
| vhost | string | The virtual host the connection opens. Empty means /. |
| tls | tlsconfig.ClientConfig | Sets the connection's TLS settings when enabled, re-reading the CA and key pair as they rotate. Its problems are reported under tls. See [tls/tlsconfig](../../tls/tlsconfig/README.md) for its fields. |
| connect_timeout | duration | Bounds each attempt to connect to an address, the TCP connect and the TLS and AMQP handshakes together. Zero means 10s. |
| heartbeat | duration | The heartbeat interval the connection asks the broker for, 1s or more; the shorter of it and the broker's applies. Zero means 10s. Heartbeats can't be turned off. |
| reconnect_interval | duration | The wait before the first reconnect attempt after the connection drops. Repeated failures back off, doubling up to 16 times it, less up to a quarter of jitter. Zero means 5s. |

Every problem is reported at once, each under its own key: no addresses; an address that isn't a non-empty host, a host name or an IP address with an IPv6 one in brackets (and only an IPv6 one), and a port from 1 to 65535, or that amqp091 couldn't parse in a URL, under addrs[i] with ErrInvalidAddress; no user; a negative duration; a heartbeat above zero and under 1s, which amqp091 would read as "use the broker's interval"; the tls section's problems; and, with TLS verifying against a CA, insecure_skip_verify off, and several addresses, any of them an IP address, no server_name, under tls.server_name with ErrServerNameRequired.

**Building connects.** A connection connects as it's built, and fails to build when no address accepts it. A named connection is built when something injects it, before the app starts, so an unreachable broker or rejected credentials fail building the app. Building blocks graph construction for up to the number of addresses times connect_timeout, and fx's start timeout doesn't cover it. A named connection built before the app fails to build, or before a start that fails and rolls back, stays connected and reconnecting until the process exits, since fx runs no OnStop for it.

**Stopping can wait on a reconnect.** go-rabbitmq's close waits for a connect attempt in progress. When the addresses time out rather than refuse, as on a black-holed network, that wait can last up to the number of addresses times connect_timeout. On a half-open connection, the close waits for a close-ok that never comes, until heartbeats time out after about three heartbeat intervals. The app's stop gives up when its context ends first and returns an error naming the client, leaving the close to finish in the background.

**TLS across several brokers.** Each broker is verified under the host it's dialled at, unless server_name is set, so a certificate needs to carry only its own broker's name. A single address given as an IP address is verified against that address, so its certificate needs to carry it. With a CA set, several addresses with an IP address among them need a server_name every broker's certificate carries: crypto/tls sends no name for an IP address, so there'd be nothing to verify that broker under. With the system roots, an IP address is verified against the certificate's IP addresses, and no server_name is needed.

**Credentials stay out of logs and errors.** The connection's URLs are built from the fields as it connects, and never reach an error. Errors name the addresses, and a URL in go-rabbitmq's log lines, whether a string or inside a *url.Error, has its password masked.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides the Provider, over the app's *slog.Logger when it has one. Builds no connection itself. |
| ProvideClient | Provides a connection under a name, built through the app's Provider with WithName from the Config a constructor returns, optionally with an error. Nothing is built, and no file read, unless something injects the connection. Connects as it's built, so an unreachable broker or rejected credentials fail building the app. Closes it when the app stops, bounded by the stop context. Every failure names the client. Fails startup with ErrInvalidName for an invalid name, and when a name is provided twice. Further fx annotations apply to the constructor after its own. |
| NameTag | Returns the name tag a connection is provided under: name:"amqpclient:client:NAME". |
| Provider | Builds a *rabbitmq.Conn from a Config and any Options, connecting before it returns. Validates the Config, reads the password and the TLS material, which are then re-read, and fails for material that can't be loaded or when no address accepts. Registers nothing: the caller closes the connection, once, since a second close blocks forever. Skips a nil Option. |
| Option | A per-build setting of a Provider. |
| WithName | Names the connection: the broker lists it under the name as its connection name, and every record it logs, the password's and tlsconfig's included, carries the name as client. An empty name adds nothing. ProvideClient passes it for every connection. |
| WithReloadInterval | Sets the least time between checks of the connection's password and TLS files for changes. Zero means 30s. A negative interval fails the build of a connection with a password or TLS enabled. Developer wiring, not operator config: under fx, set it through a decoration of the Provider. |
| ProviderParams | NewProvider's input: an optional Logger. |
| ProviderParams.Logger | Receives the connections' records: go-rabbitmq's own, and the password's and tlsconfig's, as they load and rotate. Nil discards them. |
| NewProvider | Returns a Provider whose connections log through ProviderParams.Logger. |
| Config | A connection's operator settings. Its fields carry no validate tags, so Config.Validate always runs and reports every problem together. |
| Config.Validate | Returns every problem with the Config, each under its key, as listed under Configuration. Reads no files. |
| DefaultVhost | /, used when vhost is empty. |
| DefaultConnectTimeout | 10s, used when connect_timeout is zero. |
| DefaultHeartbeat | 10s, used when heartbeat is zero. |
| DefaultReconnectInterval | 5s, used when reconnect_interval is zero. |
| ErrInvalidAddress | An address that isn't a non-empty host and a port from 1 to 65535, with an IPv6 host in brackets, or that amqp091 couldn't parse in a URL. |
| ErrServerNameRequired | TLS verifying against a CA, insecure_skip_verify off, with several addresses, any of them an IP address, and no server_name. |
| ErrInvalidName | A ProvideClient name that's empty or holds a character other than a letter, a digit, -, _ or the full stop. Carries the name. |

## Usage

### Standalone

Build a connection through a Provider and close it, once, when you're done with it. It's connected when the Provider returns:

```go
p := amqpclient.NewProvider(amqpclient.ProviderParams{Logger: logger})

conn, err := p(amqpclient.Config{
	Addrs:    []string{"rabbitmq-0.internal:5672", "rabbitmq-1.internal:5672"},
	User:     "orders",
	Password: configvalue.Literal(password),
}, amqpclient.WithName("orders"))
if err != nil {
	return err
}
defer conn.Close()
```

The module keeps nothing for a connection it didn't provide, so closing it is all the clean-up there is.

### With fx

A module that publishes or consumes owns its connection. Its `Module` provides the connection with `ProvideClient` and a constructor that returns the connection's Config, usually embedded in the module's own:

```go
package orders

// Config is the orders module's operator config: its connection's settings.
type Config struct {
	AMQP amqpclient.Config `mapstructure:"amqp"`
}

var Module = fx.Module("orders",
	amqpclient.ProvideClient("orders", func(c Config) amqpclient.Config {
		return c.AMQP
	}),
	fx.Provide(fx.Annotate(NewPublisher, fx.ParamTags(amqpclient.NameTag("orders")))),
)

func NewPublisher(conn *rabbitmq.Conn) (*rabbitmq.Publisher, error) {
	return rabbitmq.NewPublisher(conn)
}
```

The app lists `amqpclient.Module` once. A command that never injects the connection never builds it, never reads its files and never connects:

```toml
[orders.amqp]
addrs = ["rabbitmq-0.internal:5671", "rabbitmq-1.internal:5671", "rabbitmq-2.internal:5671"]
user = "orders"
password = "file:///var/run/secrets/orders-amqp/password"
vhost = "orders"

[orders.amqp.tls]
enabled = true
ca = "file:///var/run/secrets/orders-amqp/ca.pem"
```

**Don't close a named connection.** The app closes it when it stops. go-rabbitmq's second close blocks forever, so a connection its user closed would hold the app's stop until the stop context ends, and stop then returns an error naming the client.

Close publishers and consumers built on the connection before it closes: under fx, by appending their own OnStop hooks after the connection is built, which fx runs first.

#### Health checks

The module adds no check of its own. Wire one with [httphealth](../../http/httphealth/README.md)'s `ProvideCheck` and the connection's `IsClosed`, bounded by the check's context: `IsClosed` waits for a reconnect attempt in progress, which can take connect_timeout per address. A check that runs out of time counts as unhealthy:

```go
httphealth.ProvideCheck("orders-amqp", func(p struct {
	fx.In

	Conn *rabbitmq.Conn `name:"amqpclient:client:orders"`
}) httphealth.CheckFunc {
	return func(ctx context.Context) error {
		closed := make(chan bool, 1)

		go func() { closed <- p.Conn.IsClosed() }()

		select {
		case isClosed := <-closed:
			if isClosed {
				return errors.New("amqp connection closed")
			}

			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
})
```

#### Decorating the Provider

Every connection `ProvideClient` provides is built through the Provider, so an `fx.Decorate` of the Provider at the app's root applies to every connection. It's how fx-built connections get per-build options, such as a shorter reload interval:

```go
fx.Decorate(func(p amqpclient.Provider) amqpclient.Provider {
	return func(cfg amqpclient.Config, opts ...amqpclient.Option) (*rabbitmq.Conn, error) {
		return p(cfg, append(opts, amqpclient.WithReloadInterval(10*time.Second))...)
	}
})
```

#### Logging

Records go through the app's `*slog.Logger`, each carrying the connection's name as `client`: `amqp password loaded` and `amqp password reloaded` at Info as a file-backed password loads and rotates, and `reading amqp password failed, keeping the last good one` at Warn, each naming the file and never the password, and tlsconfig's as the TLS material does.

go-rabbitmq's own log output comes as `amqp client`, with its line as `text`: a dropped connection and a failed reconnect at Error, a failed connect to one address and a reconnect at Warn, and its narration of waits and closes at Debug. Its default logger, which writes through the standard log package, is never used. A string argument that's a URL with user info is masked through [url/urlmask](../../url/urlmask/README.md) before the line is formatted, and so is the URL of every *url.Error inside an error argument.

#### Out of scope

The module builds and keeps connections alive, and nothing on top of them: publishers and consumers, payloads and content types, declaring exchanges, queues and bindings, and telemetry, which is per publish and per delivery, come from go-rabbitmq directly or from later modules.
