# Proposal

## Why

configloader's `_FILE` twin reads a file once, at load, for every key, so a credential that rotates while the program runs needs a `*_file` field and reload code in the module that uses it. tlsconfig is the only module with that code, and its reloader is unexported. Where a value comes from should be the operator's choice at deploy time, made in the value itself, and only for fields whose type supports it.

## What Changes

- New module `config/configvalue`: config field types whose value comes from config or from a file, and a reloader that keeps file-backed values current.
  - `Value[T]` takes a literal or an RFC 8089 `file:` URI (`file:///run/secrets/db`). A file-backed value refreshes during use and keeps its last good value when a refresh fails.
  - `File[T]` takes a plain path, for fields that keep an existing `*_file` key working.
  - `String`, `Bytes`, `Int` and `Float` are aliases for `Value[string]`, `Value[[]byte]`, `Value[int]` and `Value[float64]`.

  Loading a config reads no files; the module using a value opens it. Several values can refresh together as one, such as a certificate and its key.
- **BREAKING** configloader no longer reads `<ENV>_FILE` for every key. Its both-set error, its 1 MiB limit (which moves to configvalue), the twin half of its env name collision check, and the "never `x` beside `x_file`" naming ban all go.
- **BREAKING** tlsconfig gains `cert`, `key`, `ca` and `client_ca` keys, which take inline PEM or a `file:` URI. The existing `cert_file`, `key_file`, `ca_file` and `client_ca_file` keys go, and fail the load as unknown. tlsconfig refreshes through configvalue's reloader, and its own reloader goes.
- **BREAKING** tlsconfig's `reload_interval` key goes. The interval becomes developer wiring: 30 seconds unless the code building the TLS configuration sets another through an option.
- httpserver gains a per-build Provider option that sets its TLS reload interval. httpserver and telemetry embed tlsconfig's configs, so their TLS sections gain the new keys and lose the `_file` keys and `reload_interval`.

## Capabilities

### New Capabilities

- `configvalue`: config values given as literals or file URIs, opened by the module that uses them and kept current as their files change.

### Modified Capabilities

- `configloader`: the `_FILE` twin is removed, along with every requirement, scenario and log record that names it.
- `tlsconfig`: TLS material is given inline or by `file:` URI under new keys that replace the `_file` keys, and the reload interval becomes developer wiring.
- `httpserver`: a server's TLS reload interval can be set when it's built. Its TLS section's keys, lazy reading and rejection of `reload_interval` and the `_file` keys are specified here, because they're tested through configloader.

## Impact

- `config/configvalue` (new): exposed as field types and plain functions. It has no Module, no Config of its own and no runner, because it starts nothing: refreshing happens during the calls that read a value. Standard library only, with `net/url` parsing `file:` URIs.
- `config/configloader`: the exported API changes, because `ErrEnvAndFileSet` and `ErrSecretFileTooLarge` are removed. Loading changes in its internals (the env binding and the collision check), and a number or boolean in the config file now decodes into a struct that decodes itself from text, so `limit: 5` sets a `configvalue.Int`. Its go.mod gains a requirement on configvalue, for tests of configvalue's loading. The README, `docs/config.md` and the spec's Purpose line ("secrets can come from files") need updating.
- `tls/tlsconfig`: the exported API changes:
  - `ServerConfig` and `ClientConfig` gain `configvalue.Bytes` fields and lose their `*File` fields;
  - `ReloadInterval` and `DefaultReloadInterval` are removed;
  - both `TLSConfig` methods take variadic options;
  - `ErrNegativeReloadInterval` stays as an alias of configvalue's negative-interval sentinel.

  The internals change too: the reloader is replaced by configvalue's. `docs/tls.md` needs updating, since it turned down a shared reloader module.
- `http/httpserver`: the exported API gains a Provider option that sets the TLS reload interval. Its go.mod requires the new tlsconfig, and its README's TLS env names and options change.
- `telemetry`: its exported API doesn't change, and its `TLSConfig` calls still compile, since the new options are variadic. Its go.mod requires the new tlsconfig, and its TLS section gains the new keys. Its `headers` entries can no longer come from `_FILE` (such as `MY_SVC_TELEMETRY_HEADERS_AUTHORIZATION_FILE`). No known user relies on that, so it gets a README migration note; making `headers` a `configvalue.String` map is a small follow-up if one ever does. No requirement changes.
- `openspec/config.yaml`: the constitution's `x` and `x_file` rule and its `*_file` rule are rewritten around configvalue.
- Release order: configvalue, then configloader and tlsconfig, then httpserver and telemetry.
