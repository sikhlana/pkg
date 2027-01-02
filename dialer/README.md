# dialer

Gives an app's clients named ways out of the process, which the operator defines: directly, or through whatever a backend brings, such as an SSH server, a proxy or a VPN. Each dialer connects when something first dials through it, is proved to work as the app starts, and closes after the clients that use it.

## Configuration

The operator defines the dialers, as entries under the app's dialers section, and a client's own config names the one it uses. The code lists the backends they may run on: ProvideNative, a backend module, which is [ssh/sshdialer](../ssh/sshdialer/README.md) or [dialer/socks5dialer](./socks5dialer/README.md), or one of the app's own. dialer registers none of its own accord. The app's Config type is dialer.Config over its own struct of backend sections, one field per backend that takes one, tagged with the backend's name and marked `validate:"-"`.

| Field | Type | Description |
|-------|------|-------------|
| name | EntryConfig | A dialer's entry, keyed by its name: lowercase letters, digits, - and _. Any other name fails startup with ErrInvalidName. No code declares the names, since only other config keys refer to them. |
| name.backend | string | The backend the dialer's connections go through, among those the app lists. Unset, it's the only one; with several it's required, failing startup with ErrChoiceRequired. One that names none fails startup with ErrUndeclared, and any entry with no backend listed with ErrNothingDeclared. Every entry's backend is checked as the app starts, used or not. |
| name.(backend name) | the backend's section | The entry's section for each backend the app's struct names, such as private.wireguard. Only the section of the backend the entry resolves to is checked, once something asks for the dialer. A problem fails whatever asked, under its own key, such as dialers.private.wireguard.endpoint. A section under a name the app's struct doesn't name fails at load as an unknown key. |

```go
type DialerBackends struct {
	Wireguard WireguardConfig `mapstructure:"wireguard" validate:"-"`
}

type AppConfig struct {
	Dialers dialer.Config[DialerBackends] `mapstructure:"dialers"`
}
```

```yaml
dialers:
  private:
    backend: wireguard
    wireguard:
      endpoint: vpn.example.com:51820
  partner:
    backend: native
```

**Name a dialer after what it reaches**, such as private or partner, not after how it gets there. Environments then differ by backend alone, each keeping the same sections: private goes through the VPN in production and is native in development, where a name such as vpn would be wrong.

**An entry has to be in the config file, or in the app's defaults, before the environment can fill it.** An empty one will do: with `private:` in the file, `MY_SVC_DIALERS_PRIVATE_BACKEND` and `MY_SVC_DIALERS_PRIVATE_WIREGUARD_ENDPOINT` set the rest. Without it, those variables are ignored.

**An app whose commands share one config file** lists, in each command, every backend the file's entries name, since every entry's backend is checked. A command needn't use them all: a dialer nothing asks for connects to nothing, and its section isn't checked.

Each field of the app's backend sections must be keyed by a registered backend's name, or startup fails with ErrUndeclared, and typed as that backend's section, or it fails with ErrInvalidBuild. A backend the struct has no field for gets a zero section. Errors call the section dialers, whatever the app calls it.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides Dialers over the entries of the app's Config. Registers no backend. Checks the entries' names and backends and the app's backend sections as the app is built, whether or not anything asks for a dialer. An app with no entries starts. |
| Config | dialer's operator config, generic over the app's struct of backend sections: an EntryConfig for each dialer, by name. |
| EntryConfig | One dialer's entry. |
| EntryConfig.Backend | The backend the dialer is on. |
| EntryConfig.Backends | The app's backend sections, squashed beside the backend's name. |
| ProvideConfig | Gives Module the app's Config from a constructor taking anything fx can supply. A constructor returning anything else, or a Config whose sections aren't a struct, fails startup with ErrInvalidBuild, and so does one whose own inputs are missing, with fx's error. Without it, the app has no dialers. |
| ProvideBackend | Registers a backend by name. Its constructor, taking anything fx can supply, returns a factory that builds one dialer's backend from the dialer's name and its section, of the backend's own type, and checks that section. The factory runs once for each dialer something asks for. Fails startup with ErrInvalidName, ErrDuplicateBackend, or ErrInvalidBuild for a constructor of another shape. Takes fx annotations for the constructor's inputs; one that tags the result fails startup. |
| ProvideNative | Registers Native as the backend native. It takes no settings; its section is an empty struct. |
| Dialers | Hands out the dialers by name and owns their backends. Opens those asked for before the app started, all at once, as it starts, and closes every one built as it stops. When one fails to open, startup fails, naming it, and all of them are closed. It isn't opened again. Safe for concurrent use. |
| Dialers.Dialer | Returns the dialer of a name, the same one for every call, building its backend the first time and connecting nothing. Fails with ErrUnknownDialer for a name no entry defines, and on a nil Dialers; with each problem in the entry's section, under its key; and with ErrClosed once the app has stopped, for a dialer nothing had asked for. |
| Dialer | One of the operator's dialers. Safe for concurrent use. |
| Dialer.DialContext | Connects to an address through the dialer, where its host name is resolved, connecting the dialer itself first when it has to. Returns the backend's connection as it is. |
| New | Returns Dialers over the given backends, opening nothing until the lifecycle starts, for an app without fx. Closes every backend it's given, used or not. Fails with ErrInvalidName for each name that breaks the rule. |
| Params | New's input, a plain struct filled by hand. |
| Params.Lifecycle | Opens the dialers in use when it starts, and closes every backend when it stops. |
| Params.Backends | The dialers' backends, by the dialers' names, each built and not opened. |
| Backend | One way out of the process, as described under Writing a backend. |
| Backend.Open | Proves that the way out works. Called at most once, as the app starts. |
| Backend.DialContext | Connects to an address, making whatever connection of its own it needs first. |
| Backend.Close | Releases what the backend holds. Called once as the app stops, whether or not it was opened. |
| Native | The native backend: connects directly, as a net.Dialer does, resolving host names in the process. |
| NewNative | Returns a Native, for New. |
| Native.Open | Does nothing. |
| Native.DialContext | Connects to an address. Fails with ErrClosed once the backend has closed. |
| Native.Close | Ends every dial under way, and leaves the connections already made to their users. |
| ErrInvalidName | A dialer or backend name that's empty or holds a character other than a lowercase letter, a digit, - or _. fxwiring's sentinel, re-exported. |
| ErrUndeclared | An entry's backend naming no registered one, or a backend section keyed by none. Names the key or the field, and the registered backends. fxwiring's sentinel, re-exported. |
| ErrChoiceRequired | An entry with no backend and several registered. fxwiring's sentinel, re-exported. |
| ErrNothingDeclared | An entry with no backend registered at all. fxwiring's sentinel, re-exported. |
| ErrInvalidBuild | A backend constructor not returning a factory, a ProvideConfig constructor not returning a Config, or a backend section of another type than its backend's. fxwiring's sentinel, re-exported. |
| ErrDuplicateBackend | Two backends registered under one name. Carries the name. |
| ErrUnknownDialer | A dialer no entry defines, or any dialer when no Dialers or no Config reached what asked: the app doesn't list Module or ProvideConfig, or something they need isn't provided. Carries the name, and the dialers there are or which of those it was. |
| ErrClosed | A dial once the app has stopped, or through a Native that has closed; Dialers.Dialer once the app has stopped, for a dialer nothing had asked for; and starting an app again whose clients use a dialer. |

## Usage

### Standalone

Build Dialers from a backend per name:

```go
dialers, err := dialer.New(dialer.Params{
	Lifecycle: lc,
	Backends:  map[string]dialer.Backend{"private": dialer.NewNative()},
})
if err != nil {
	return err
}

private, err := dialers.Dialer("private")
if err != nil {
	return err
}

if err := lc.Start(ctx); err != nil {
	return err
}

conn, err := private.DialContext(ctx, "tcp", "db.internal:5432")
```

`lc` is an `fx.Lifecycle` you start and stop yourself. Starting it opens the dialers asked for by then, and stopping it closes every backend. In a test, pass `fxtest.NewLifecycle(t)`.

### With fx

List the Module and the backends, and hand over the app's Config:

```go
fx.Options(
	dialer.Module,
	dialer.ProvideNative(),
	ProvideWireguard(),
	dialer.ProvideConfig(func(c AppConfig) dialer.Config[DialerBackends] { return c.Dialers }),
)
```

A client asks for the dialer its config names in its constructor, and dials through it in place of a net.Dialer. It takes Dialers as an optional input, so an app that uses no dialers needn't list the Module, and it needs no check for that: a name asked of a nil Dialers fails as an unknown one.

```go
type Params struct {
	fx.In

	Config    Config
	Dialers   *dialer.Dialers `optional:"true"`
	Lifecycle fx.Lifecycle
}

func New(p Params) (*Client, error) {
	c := &Client{dial: (&net.Dialer{}).DialContext}

	if p.Config.Dialer != "" {
		d, err := p.Dialers.Dialer(p.Config.Dialer)
		if err != nil {
			return nil, err
		}

		c.dial = d.DialContext
	}

	p.Lifecycle.Append(fx.StartStopHook(c.start, c.stop))

	return c, nil
}
```

Asking in the constructor is what puts the dialer's life around the client's: it opens before the client's start hook runs, and closes once its stop hook has. A dialer can be dialled before the app starts, for a client that connects in its constructor. One asked for while the app runs isn't proved at startup; its first dial is the proof.

Nothing falls back to a direct connection. A client whose dialer isn't defined fails to build, and one whose dialer can't connect fails to dial.

#### Errors

A failed dial returns a `*net.OpError` whose operation is dial, as a direct one does, so clients retry it alike. It names the address and the dialer, and matches the backend's own error and, once the context has ended, the context's:

```text
dial tcp db.internal:5432: dialer private: <the backend's error>
```

It's a timeout when the backend's error was one.

#### Writing a backend

An app registers a way out of its own under a name, and an entry's backend picks it as it does any other:

```go
func ProvideWireguard() fx.Option {
	return dialer.ProvideBackend("wireguard", func(logger *slog.Logger) func(string, WireguardConfig) (dialer.Backend, error) {
		return func(name string, cfg WireguardConfig) (dialer.Backend, error) {
			if err := configvalidator.Validate(&cfg); err != nil {
				return nil, err // reported under dialers.<name>.wireguard
			}

			return newTunnel(name, cfg, logger), nil
		}
	})
}
```

Return the section's problems as configvalidator gives them, without wrapping them, and each is reported under the key the operator wrote.

Database drivers, brokers and HTTP clients run over what a backend returns, so it has to keep the whole contract:

- **Building one opens nothing.**
- **DialContext is called from many goroutines**, before, during and after Open, and makes whatever connection it needs. It returns as soon as its context ends, with an error matching the context's. It leaves host names to the far side, and an address that fails doesn't affect the next.
- **A connection behaves as a TCP one does.** It outlives the context it was dialled with, which callers end as soon as the dial returns. Deadlines work, and a call whose deadline passes fails with an error that matches os.ErrDeadlineExceeded and reports a timeout, as net.Conn says: that's how the MySQL client tells a good idle connection from a lost one. Reads, writes and a close can happen at once, and a close ends a waiting call. Its remote address, dialled through the same backend, reaches the same server: that's how a cancelled Postgres query is stopped.
- **Open proves that the way out works**, within its context. It's called at most once, perhaps after a dial has connected already.
- **Close is called once**, whether or not Open was or succeeded, except in an app that fails before its dialers' turn to start, which never calls it, since fx stops only what had started: what a dial connected by then lasts until the process ends. It ends an attempt to connect, and may end the connections still open. A dial after it fails.

## Test Helpers

[testing/dialertest](../testing/dialertest/README.md) proves that a backend keeps the contract above, for a backend's own tests. Give it a function that returns a new backend, not opened, which reaches the test process on 127.0.0.1:

```go
dialertest.Conformance(t, func(*testing.T) dialer.Backend {
	return newTunnel("private", cfg, logger)
})
```
