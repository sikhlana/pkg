# Design

## Context

See proposal.md (Why) for the motivation. Four facts shape the approach:

- configloader's `bindLeaf` (config/configloader/layers.go) reads `<ENV>_FILE` for every leaf, once, into viper's override layer. configloader already decodes any type that decodes itself from text, through mapstructure's text-unmarshaller hook, scrubbed so errors never echo a value.
- tlsconfig's `reloader[T]` (tls/tlsconfig/reloader.go) is already generic over a `format[T]` (parse, describe, check) and labels its records with a `name`. It's standard library only, refreshes during handshakes rather than through a watcher, compares contents by digest, and remembers rejected contents. `docs/tls.md` records why, and why a shared reloader module was turned down while tlsconfig was its only user.
- httpserver's spec promises that a server that's neither run nor injected never touches its TLS files, and tlsconfig's spec promises that a disabled config reads no files. Any design that reads files while loading config breaks both.
- tlsconfig's spec requires a key pair that "can't be read or parsed" to fail naming both paths (`openspec/specs/tlsconfig/spec.md`, client and server key pair requirements).

## Goals / Non-Goals

**Goals:**

- The operator chooses, in the value, whether a setting is literal or comes from a file, for fields whose type supports it. That type replaces configloader's `_FILE` twin.
- One reloader in the repo, public because those types need something to open them. tlsconfig is its only user today.
- tlsconfig takes its material under `cert`, `key`, `ca` and `client_ca` only; its `_file` keys go (see "Changes after apply").

**Non-Goals:**

- Hot-reloading the config file or anything configloader loads. Only values a module opens through configvalue refresh.
- An operator switch for watching. Every file-backed value is kept current; whether that matters depends on the consumer (see Risks).
- Schemes other than `file:`, such as `env:` or `https:`. Any other scheme is a literal today, which keeps adding one later possible.
- Number types beyond `int` and `float64`. `Value[T]` covers `string`, `[]byte`, `int`, `float64` and any type that decodes itself from text, with `Int`, `Float` and `Bytes` aliases beside `String`.
- A file watcher (fsnotify). The reasons in `docs/tls.md` still hold.

## Decisions

### Field types are structs that decode from text

`Value[T]` and `File[T]` are structs with unexported fields that implement `encoding.TextUnmarshaler`. configloader decodes them through its existing text hook and treats them as leaves, so they're settable from the config file and the environment like any other key. `String` is `type String = Value[string]`.

Keeping the fields unexported is the point. A named primitive (`type String string`) would hold `file:///run/secrets/db` as its text, and `db.Connect(string(cfg.Password))` would compile and send the URI as the password. `type Int int` couldn't hold a URI at all. A struct forces every read through a method.

T is a `string`, a `[]byte` or a type whose pointer implements `encoding.TextUnmarshaler`. A literal decodes at load, so a malformed literal fails the load naming its key, as any other bad value does. Setting a value of an unsupported type fails the load naming the key and the type. An unset field is never decoded, so the type is only checked once something sets it.

Alternatives:
- Named primitive types, as first sketched. Rejected for the reasons above.
- A `config:"file"` struct tag that tells configloader to treat a field as a file. Rejected: it puts configloader back in the business of knowing about files, it can sit on a plain `string` field and silently produce `file:///…` strings, and the URI rewrite it implies can't express a relative path.

### Text with the `file` scheme is an RFC 8089 URI, parsed by `net/url`

`url.Parse` handles the fiddly parts (authority, percent-decoding, the opaque form). configvalue adds policy on top:

| Text | Result |
|---|---|
| file:///etc/tls/tls.crt | backed by /etc/tls/tls.crt |
| file:/etc/tls/tls.crt | backed by /etc/tls/tls.crt (the RFC's minimal form) |
| file://localhost/etc/x | backed by /etc/x |
| file:///run/my%20secrets/db | backed by /run/my secrets/db |
| file://etc/x | fails the load: a host is almost certainly a typo for file:/// |
| file:certs/tls.crt | fails the load: RFC 8089 has no relative form |
| file:///a?watch=1 or #f | fails the load: nothing goes there, and rejecting it keeps the syntax open |
| hunter2, https://… | a literal |
| empty text | unset, as for `File[T]`; an empty env variable never reaches the field, but `cert = ""` in a config file does |

The scheme comparison is case-insensitive, as RFC 3986 says. A literal that genuinely starts with `file:` is read as a URI. That's documented rather than escaped, because no real secret has needed it.

Alternatives:
- `urn:file:` and `urn:file:watch:` beside `file://`. Rejected: that's two spellings for one idea, `urn:file` isn't a registered namespace, and the watch flag is dropped (see the next decision).
- `go.lsp.dev/uri`. Rejected: it targets LSP, with Windows drive letters and editor path conversions that these modules don't need, and `net/url` already does the parsing.

### No watch flag: every file-backed value is kept current

Whether rotation reaches a consumer depends on the consumer reading per use, not on the operator. A flag on a value the module reads once would do nothing, and leaving it off a value with a per-connection hook would turn rotation off. Re-reading at most once per interval is cheap, so every opened file-backed value refreshes, and literals never change.

### `File[T]` is for exceptional cases, such as keeping an existing `*_file` key working

`File[T]` reads its text as a path, never as a URI or a literal. A relative path resolves against the working directory when the value is opened, as `os.ReadFile` does today. It was written for tlsconfig's `cert_file`, `key_file`, `ca_file` and `client_ca_file`, which were dropped after apply (see "Changes after apply" item 1), so no module in the repo uses it. It's kept deliberately for exceptional cases, such as a module that must keep an existing `*_file` key working; a new setting is a `Value`, whose `file:` URI covers the same need. Both types are opened through the same reloader, so a `File` behaves exactly like a `file:` URI.

The name follows the constitution's `*_file` rule (`CertFile configvalue.File[[]byte]`). `FromFS` was rejected because "FS" in Go means `io/fs.FS`, which can't take absolute paths, and a `From…` prefix reads as a constructor. `Path` was rejected because the constitution keeps `*_path` for paths used as paths.

### configloader reads nothing and doesn't import configvalue

The types decode through configloader's existing text hook, so configloader needs no knowledge of them. Its only change is removing the `_FILE` twin. Files are opened by the module that uses them, when it builds the thing that uses them, so failing fast happens in the module that knows whether the value is needed. That keeps httpserver's and tlsconfig's laziness guarantees.

Alternative: configloader opens every value after decoding. Rejected: it would read the TLS files of servers a command never runs, and fail a load over a disabled TLS section whose paths don't exist.

### The exported surface

```go
type Value[T any] struct{ /* unexported */ } // a literal or a file: URI
type File[T any] struct{ /* unexported */ }  // always a path
type String = Value[string]
type Bytes = Value[[]byte]
type Int = Value[int]
type Float = Value[float64]

func Literal[T any](v T) Value[T]  // for Options.Defaults and code that builds configs
func FromPath[T any](path string) File[T]

func (v Value[T]) IsSet() bool
func (v Value[T]) Path() (string, bool) // the backing file, if any
func (v Value[T]) String() string       // the path, or a redaction for a literal
func (v Value[T]) LogValue() slog.Value
func (v *Value[T]) UnmarshalText(text []byte) error
// File[T] has the same methods, without Path's bool.

// Source is one input to Open: any Value or File. Sealed.
type Source interface{ source() }

type Options[T any] struct {
	Name     string                // labels records: "<name> loaded", "reading <name> failed, keeping the last good one"; empty means "config value"
	Attrs    []slog.Attr           // added to every record the Reloader writes, such as a label per source; never anything secret
	Logger   *slog.Logger          // nil discards records
	Interval time.Duration         // zero means DefaultInterval; negative makes Open fail with ErrNegativeInterval, the one check of this rule
	Check    func(v T) error       // applied to refreshes only; nil accepts any value that parses
	Describe func(v T) []slog.Attr // attributes naming a value in records, never anything secret; nil adds none
}

// Open reads every source, parses their contents together with parse, and returns a Reloader holding the result.
func Open[T any](parse func(contents [][]byte) (T, error), o Options[T], sources ...Source) (*Reloader[T], error)

// Open opens one value, decoding it by its type.
func (v Value[T]) Open(o Options[T]) (*Reloader[T], error)
func (f File[T]) Open(o Options[T]) (*Reloader[T], error)

// Get returns the current value, first refreshing it when the interval has passed and no other caller is checking.
func (r *Reloader[T]) Get(ctx context.Context) T
```

`Get` returns `T`, not `*T`: a secret is used as a value. tlsconfig opens `Reloader[*tls.Certificate]` and `Reloader[*x509.CertPool]`, so it gets the pointers crypto/tls wants. A literal source contributes bytes to `parse`, so an inline certificate and a key file parse together. Which bytes:
- its original text, when it was decoded from config;
- the bytes, for `Literal([]byte)` or `Literal(string)`;
- its text form, for a type that implements `encoding.TextMarshaler`.

Package-level `Open` rejects any other literal source with an error naming the type. Only `[]byte` literals are sources today (tlsconfig), so this is documented, not built out.

### Contents decode by type, and every read is capped

A file-backed `string` drops trailing CR and LF, the rule configloader's `_FILE` used. A `[]byte` keeps its bytes as they are, because trimming would corrupt binary contents such as a DER key. A text-decoded type gets the trimmed text. Every read stops at 1 MiB, the limit configloader applied to `_FILE`, so a path pointing at a large file by mistake can't fill memory on every check.

### The logger and the interval are developer wiring

Whoever opens a value passes the name, the logger and the interval. tlsconfig passes its existing record names ("tls server key pair", "tls client key pair", "tls client CAs", "tls CAs") as `Name`, and its per-source key labels as `Attrs`: `cert_file` and `key_file` with their paths for the deprecated form, `cert` and `key` with the file path or `inline` (never PEM) for the new form, and the same for `ca`, `ca_file`, `client_ca` and `client_ca_file`. Records for the deprecated keys then keep today's message and attribute keys, so log queries on `cert_file` keep matching; the new keys add their own. A nil logger discards records; today's `newReloader` requires a non-nil one, and that changes. tlsconfig's `reload_interval` key goes, because no operator was known to tune it.

The interval stays settable as developer wiring all the way to httpserver. Both tlsconfig `TLSConfig` methods take variadic options, one of which sets the interval. Zero means the default, and a negative value fails the build when configvalue's `Open` rejects it. tlsconfig declares `var ErrNegativeReloadInterval = configvalue.ErrNegativeInterval`, so its exported name and its spec hold with one check of the rule. httpserver's Provider takes a matching per-build option beside `WithName` and passes it on. Under fx, a server built by `ProvideServer` gets it through a decoration of the Provider, the documented way to change how every server is built. The need is httpserver's rotation test: it serves on a real socket, so `testing/synctest` can't fake the 30 seconds the way tlsconfig's own tests do.

Alternatives:
- Fixing tlsconfig at 30s and having httpserver's test wait, skipped under `-short`. Rejected in favour of a fast test of the rotation scenario.
- An fx wiring value (an AsX/WithX pair). Rejected: httpserver's per-build settings are already Provider Options, and a decoration reaches fx-built servers.

telemetry calls `TLSConfig` with no options and exposes none.

### One reloader for one source or several

The reloader's code, its digest comparison, its once-only reporting of rejected contents, and its TryLock, so that a reader never waits on a check, all move from tlsconfig unchanged in behaviour. That move should be checked the way `docs/layout.md` describes for refactors. Literal sources are never re-read. A reloader with no file-backed sources never refreshes.

### Opening errors name every file path, and callers name keys

`Open` prefixes every error with every file path it opened, once: `opening <paths>: %w`. That covers read, too-large, unset and parse failures, so a key pair error names both the certificate and key paths whichever file failed, which tlsconfig's spec requires. Errors still match their cause through `%w`. On a read failure the failing path appears twice, once in the prefix and once in the `*fs.PathError`; that's accepted. When every source is a literal, the prefix names no path, and an error never contains a literal.

tlsconfig wraps without paths and names the keys it read instead: `loading key pair from cert and key: %w`, or `cert_file and key_file` for the deprecated form, and the same for `ca` and `client_ca`. An inline setting is then named by its key, as tlsconfig's new requirement says.

Alternatives:
- configvalue names only the failing path. Rejected: a missing key file would then produce an error naming only the key path, breaking tlsconfig's both-paths guarantee.
- configvalue names no paths, and callers name them. Rejected: every caller would have to remember to.

### A value never prints its literal

`String` and `LogValue` show the backing path, or `[redacted]` for a literal, so `%v` or a logged config can't leak a secret given inline. That matches configloader's rule that records and errors never contain values.

### Presence and conflicts are checked in Validate methods

go-playground's `required` tag isn't relied on for struct types. A module checks `IsSet` in its `Validate` method, as tlsconfig already does for its cross-field rules. tlsconfig's `Validate` gains the set-twice check: an enabled config that sets a setting under both its key and its `_file` key fails with `ErrSetTwice`, naming both keys. Its existing checks (missing pair, incomplete pair, client CA required or unused) count either form as set.

### Loader-dependent scenarios are tested where configloader is already a dependency

configvalue's and tlsconfig's go.mod stay free of configloader, and so of viper.

- configvalue's loading requirements (literal or URI, file paths, literal decoding, loading reads no files) are tested in configloader's suite. configloader gains a requirement on configvalue, which is standard library only and never imports configloader, so there's no cycle, and configvalue still releases first.
- tlsconfig's loader-dependent guarantees (keys and env names, the deprecated keys, loading reading no files, both forms failing the load, `reload_interval` rejected) are specified in httpserver's delta and tested in `http/httpserver/config_test.go`, which already loads through configloader. configloader's suite can't host them, since configloader releases in the same tier as tlsconfig 0.2.0.

### Package location

`config/configvalue` follows the `<group>/<group><name>` rule and releases with the config modules.

### Constitution rules

The ban on `x` beside `x_file` goes, since nothing collides any more. A setting an operator may give from a file is a `configvalue.Value`. A `*_file` field is a `configvalue.File` only to keep an existing key working, or a plain string path when the module reads the file once itself. `*_path` stays for paths used as paths.

## Risks / Trade-offs

- [Deployments that set `X_FILE` for a plain key lose it, and nothing warns them, because the variable is now simply unread] → The configloader README gets a migration note. tlsconfig's four `_file` keys keep their env names as deprecated paths. telemetry's `headers` entries lose `_FILE` (such as `MY_SVC_TELEMETRY_HEADERS_AUTHORIZATION_FILE`); no known user relies on that, so telemetry gets a README migration note, and making `headers` a `configvalue.String` map is a small follow-up if one ever does.
- [Rotation only reaches consumers that read per use] → A value refreshes only when `Get` is called. A consumer that takes a credential once, such as a DSN passed to `database/sql`'s `Open`, never sees a rotation; one with a per-connection hook, such as pgx's `BeforeConnect`, does. The README's example opens in the constructor and calls `Get` at use time, and says so.
- [`Get` on a `Value[[]byte]` returns the stored slice, and a `Literal([]byte)` default shares its slice with `Options.Defaults`, since configloader's `deepCopy` copies unexported fields as they are] → No real caller writes into a secret, so there's no copy on every read. A `[]byte` from `Get` is read-only, and the README says so.
- [A literal that starts with `file:` is read as a URI] → Documented. A bad URI fails the load naming the key, so the surprise is loud.
- [Shape rules such as `min=1024` can't run at load on a file-backed value] → Rules on contents move into `Options.Check` or the module's own validation after opening. Literals still decode at load.
- [Operators setting tlsconfig's `_file` keys must migrate in the same release] → The keys fail the load as unknown, naming them, so a missed migration stops at startup rather than serving the wrong certificate. The READMEs show the `file:` URI each path becomes.
- [A pre-1.0 breaking change in four modules at once] → Minor bumps under the constitution's versioning rules, released in dependency order, one PR per tier.
- [A bigger public API for what was internal reloader code] → It's the cost `docs/tls.md` named. It's paid because the value types that replace `_FILE` need a public reloader to open them; there's no second user of the reloader today.

## Migration Plan

- Release in tiers: configvalue; then configloader and tlsconfig; then httpserver and telemetry, each requiring the published tlsconfig.
- Operators:
  - drop `reload_interval` from TLS sections, since the key now fails as unknown;
  - move each `_file` path to the key without `_file` as a `file:` URI;
  - replace any `X_FILE` for a plain key with the literal value.
- Developers: code that needs a different interval sets it through the tlsconfig or httpserver option.
- Rollback: pin the previous minor of each module. Configs carrying `reload_interval` load again under the older tlsconfig; configs using the new keys don't.

## Rationale to roll into docs at archive

- `docs/config.md` "`_FILE` and rotation": rewrite around configvalue, covering why the twin was dropped, why the source is chosen in the value, why there's no watch flag, and why files are opened lazily by the module.
- `docs/tls.md` "Rotation" and the module-split paragraph: point at configvalue, and record that the shared module was worth it because it replaces the `_FILE` twin, not because of a second consumer.

## Review fixes (2026-12-02)

1. Empty text in a `Value[T]`: it now leaves the value unset, as for `File[T]`. The spec requirement gains the sentence and an "Empty text" scenario, the URI table gains a row, and tasks 1.2 and 2.3 test it.
2. TLS log attribute keys: `Options[T]` gains `Attrs`, added to every record. tlsconfig passes its key labels through it, so records for the deprecated keys keep `cert_file`, `key_file`, `ca_file` and `client_ca_file`. The logging requirement gains an "Attributes from the module" scenario, and tasks 1.3 and 3.2 are updated.
3. `Get` returns the internal slice: noted, not acted on. A Risks line and a README note in task 1.5 say a `[]byte` from `Get` is read-only.
4. Package-level `Open` with a non-bytes literal: noted, not acted on. The exported surface says which bytes a literal source contributes, and that any other literal is rejected naming its type; task 1.3 tests the rejection.

## Changes after apply (2026-12-02)

1. tlsconfig's `_file` fields are removed rather than kept as deprecated, to keep one way to set each piece of material. `ErrSetTwice` and the set-twice requirement go with them; `cert_file`, `key_file`, `ca_file` and `client_ca_file` now fail the load as unknown keys, which httpserver's delta specifies. Records name the material by `cert`, `key`, `ca` and `client_ca`. `File[T]` was reviewed and kept, deliberately, for exceptional cases with no in-repo user; its godoc and README say a new setting should be a `Value`.
2. Both `TLSConfig` methods check a negative reload interval themselves, before opening anything, so a client with neither a CA nor a key pair fails too. configvalue's `Open` still rejects one, so a module opening values directly gets the same rule. This replaces "the one check of this rule" above.
3. configvalue decodes `int` (base 10, `strconv.Atoi`) and `float64` (`strconv.ParseFloat`), with `Int`, `Float` and `Bytes` aliases beside `String`. An int or float64 literal source gives its shortest text form to `Open`.
4. configloader gains one decode hook: a number or boolean from the config file headed for a struct that decodes itself from text is turned into its text form first, so an unquoted `limit: 5` sets a `configvalue.Int`. Targets of a numeric kind, such as `slog.Level`, keep taking the number as they did. configloader still doesn't import configvalue.
5. configvalue added three sentinels the design didn't list, as the constitution requires: `ErrInvalidFileURI`, `ErrInvalidValue` and `ErrUnsupportedType`. A `file:` URI with user info is rejected with the host rule. The Reloader adds a `paths` attribute to every record, so a record names its files even when the module gives no attributes.

## Review fixes (code review, 2026-12-02)

1. `File[T]` kept for exceptional cases with no in-repo user: its godoc, `FromPath`'s, the package doc and the README's File, FromPath and table rows say so and point new settings at `Value`; the decision above and "Changes after apply" item 1 record it.
2. The branch spans all three release tiers and can't merge as one PR. The approved split, one PR per tier, each ticking its own tasks; 2.3, 3.5, 4.4 and 5.3 stay open until their releases exist:
   - PR 1, configvalue: `config/configvalue/`, the configvalue line in `go.work`, the configvalue row of the root `README.md`, and `openspec/changes/add-configvalue/` with only 1.1 to 1.6 and 7.1 ticked.
   - PR 2, after configvalue 0.1.0 is published: `config/configloader/` and `tls/tlsconfig/` (requiring configvalue 0.1.0, tasks 2.3 and 3.5), the configloader hunk of the root `README.md`, `docs/config.md`, `docs/tls.md`, `openspec/config.yaml` and `openspec/specs/configloader/spec.md`; it ticks 2.x, 3.x, 7.2 and 7.4.
   - PR 3, after tlsconfig 0.2.0 is published: `http/httpserver/` and `telemetry/` (requiring tlsconfig 0.2.0 and configvalue 0.1.0, tasks 4.4 and 5.3); it ticks 4.x, 5.x, 6.1, 7.3 and 7.5, and the archive follows.
3. Comments over 120 columns rewrapped in configloader.go (Load), reloader.go (Value.Open), provider.go (Provider), options.go (WithTLSReloadInterval), and errors.go (ErrUnsupportedType, over with tabs at 4); config_test.go's long slice literal moved to a variable.
4. ServerConfig.TLSConfig's and ClientConfig.TLSConfig's second godoc paragraphs, and Value.Open's, refilled as continuous lines.
5. ErrUnsupportedType's comment and its README row list string, []byte, int, float64 and text-decoding types.

## What actually happened (archived 2026-12-02)

- Released in three tiers as planned: #41 configvalue 0.1.0; #42 configloader 0.2.0 and tlsconfig 0.2.0; #43 httpserver 0.3.0 and telemetry 0.3.0. httpserver and telemetry require configvalue 0.1.0 directly, since their tests build TLS settings with it.
- Deviations from the design, each recorded under "Changes after apply": tlsconfig's `_file` keys were removed instead of deprecated, with `ErrSetTwice`; `Int`, `Float` and `Bytes` were added, with a configloader hook so unquoted numbers in a config file reach them; both `TLSConfig` methods check a negative interval themselves; three extra configvalue sentinels and a `paths` record attribute.
- In #42, tlsconfig's fields were renamed from `configvalue.Value[[]byte]` to the `configvalue.Bytes` alias in a follow-up commit; the type is identical.
- Between #42 and #43 the workspace short sweep failed for httpserver and telemetry, whose unchanged tests set tlsconfig's removed fields; CI tested them with `GOWORK=off` against the published tlsconfig 0.1.0 and passed. #43 closed the gap.
- Review fixes are listed under the two "Review fixes" sections above.
- The rationale above was rolled into `docs/config.md` and `docs/tls.md`, including why `File` stays without a user, the number hook, and why the `_file` keys went rather than lingering as aliases.
- Open follow-ups: making telemetry's `headers` a `configvalue.String` map if anyone needs header values from files again; `telemetry/trace/trace.go:48` has a comment over 120 columns that predates this change.
