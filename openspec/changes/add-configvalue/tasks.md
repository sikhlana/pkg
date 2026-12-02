# Tasks

## 1. config/configvalue (new module, releases first)

- [x] 1.1 Scaffold `config/configvalue`: go.mod with the `.go-version` Go line, `VERSION` at 0.1.0, package doc in `configvalue.go`, and register it in `go.work`; verify `go build ./...` passes from the module directory and `go.mod` requires neither configloader nor viper
- [x] 1.2 Add `Value[T]`, `File[T]`, the `String` alias, `Literal`, `FromPath`, `IsSet`, `Path`, `String`, `LogValue` and `UnmarshalText`, as design.md's exported surface states. `Value` parses `file:` text with `net/url` under design.md's table of rules (case-insensitive scheme, empty or `localhost` host, absolute path, no opaque part, query or fragment; any other text is a literal). Literals decode by type (string, `[]byte`, or a pointer implementing `encoding.TextUnmarshaler`), and errors carry no literal. Write unit tests calling `UnmarshalText` directly for every row of the table, empty text leaving the value unset included, for a bad and an unsupported literal, and for redaction in `String` and `LogValue`; verify they run and pass with `-v`
- [x] 1.3 Move tlsconfig's reloader into `Open[T]`, `Value.Open`, `File.Open`, `Reloader[T]` with `Get(ctx) T`, `Source` and `Options[T]` (name labelling records, attrs added to every record, logger where nil discards, interval defaulting to `DefaultInterval`, check, describe), keeping its behaviour: digest comparison, rejected contents remembered, TryLock so no reader waits, check applied to refreshes only. Literal sources contribute their bytes as design.md states (original text, the bytes of a `[]byte` or `string`, or a `TextMarshaler`'s text) and are never re-read; any other literal source makes `Open` fail naming its type, with a test. File contents decode by type (string and text types trimmed of trailing CR and LF, `[]byte` untouched). `Open` prefixes every error with every file path opened, once, as `opening <paths>: %w`. Add the 1 MiB read limit with `ErrFileTooLarge`, plus `ErrUnset` and `ErrNegativeInterval` (the only check of a negative interval), in `errors.go`. Check the move as `docs/layout.md` describes; verify every non-import line of the old reloader appears in the new code or is accounted for
- [x] 1.4 Write `testing/synctest` tests for every scenario in `specs/configvalue/spec.md` from "Opening reads the files and fails naming them" on:
  - opening errors naming every path, and literals only;
  - decoding contents by type;
  - refresh at 29s and 30s, the symlink swap, the negative interval, a literal never changing, and concurrent reads;
  - keeping the last good value;
  - several values as one, including a literal beside a file;
  - logging, and failures reported once per change;
  - records and errors without contents.

  Verify `go test -v ./...` runs them all and they pass.
- [x] 1.5 Write `config/configvalue/README.md`: overview, Configuration, Exported Members (noting that a `[]byte` from `Get` is read-only and shared), and Usage.
  - **Standalone:** a `file:` URI and a literal for the same field.
  - **A module:** it opens a `password` value in its constructor and calls `Get` at use time, such as in a per-connection hook, with a sentence saying a value read once and kept never sees a rotation.
  - **The URI rules** and the note that a literal starting with `file:` is read as a URI.

  Add its row to the root README Modules table in alphabetical order. Verify the tables have matching column counts and no backticks in cells.
- [x] 1.6 Run the verification chain on `config/configvalue` (modernize -fix, golangci-lint run --fix, a no-fix re-run if files changed, go test ./..., govulncheck ./...); verify each step passes

## 2. config/configloader (removes the _FILE twin)

- [ ] 2.1 Remove `_FILE` handling:
  - drop the twin read in `bindLeaf`, plus `readSecret` and `maxSecretSize`, from `layers.go`;
  - drop the `_FILE` half of `checkCollisions`, and `fileSuffix`, from `table.go`;
  - drop `ErrEnvAndFileSet` and `ErrSecretFileTooLarge` from `errors.go`.

  Verify `go build ./...` passes.
- [ ] 2.2 Update the tests to the modified spec: remove the `_FILE` tests, and add or rewrite tests for "A file variable beside a plain key", "Key beside its file twin" (now loads), "Byte slice from a secret file" (env value), "Secret stays out of the environment" and the logging scenario "Key from a secret file" (no record); verify they run and pass with `-v`
- [ ] 2.3 Test configvalue's loading requirements through `Load` in configloader's suite, requiring configvalue in `config/configloader/go.mod`:
  - "A value's text is a literal or a file URI" (every scenario, including empty text in the config file loading as unset);
  - "A file field's text is always a path" (absolute, text that looks like a URI);
  - "Literals decode by type at load";
  - "Loading reads no files".

  The go.mod change waits for configvalue 0.1.0's release. Verify the tests run and pass with `-v`, and `GOWORK=off go build ./...` passes.
- [ ] 2.4 Update docs:
  - `config/configloader/README.md`: remove the "Secrets from files" section, the `_FILE` errors and the `_FILE` log row; rewrite the collision paragraph; point at configvalue for values from files.
  - The root README's configloader description ("with _FILE secrets").
  - The Purpose line of `openspec/specs/configloader/spec.md`.

  Verify `grep -rn _FILE` over those files finds only migration notes.
- [ ] 2.5 Rewrite `docs/config.md` "`_FILE` and rotation" around configvalue (why the twin went, why the source is chosen in the value, why there's no watch flag, why the module opens values lazily) and the collision paragraph that cites `tls.key` beside `tls.key_file`; verify no remaining sentence describes the twin as current behaviour
- [ ] 2.6 Rewrite the constitution's two config rules in `openspec/config.yaml` as design.md's "Constitution rules" states; verify `openspec validate add-configvalue --strict` still passes
- [ ] 2.7 Bump `config/configloader/VERSION` minor (0.1.4 to 0.2.0)
- [ ] 2.8 Run the verification chain on `config/configloader`; verify each step passes

## 3. tls/tlsconfig (adopts configvalue; waits for configvalue's release before its go.mod can require it)

- [ ] 3.1 Change the configs:
  - add `Cert`, `Key`, `CA` (client) and `ClientCA` (server) as `configvalue.Value[[]byte]` under `cert`, `key`, `ca` and `client_ca`;
  - change `CertFile`, `KeyFile`, `CAFile` and `ClientCAFile` to `configvalue.File[[]byte]` (superseded by 7.3: removed);
  - remove `ReloadInterval`, `DefaultReloadInterval` and the negative check in both `Validate` methods;
  - make `Validate`'s pair and client CA checks count either form as set, and add `ErrSetTwice` for a setting given in both forms, naming both keys (superseded by 7.3: removed).

  Verify `go build ./...` passes.
- [ ] 3.2 Rebuild the TLS configuration on configvalue:
  - add variadic options to both `TLSConfig` methods, with an option that sets the reload interval (zero means configvalue's default; a negative value is passed through, and configvalue's `Open` rejects it);
  - declare `var ErrNegativeReloadInterval = configvalue.ErrNegativeInterval` in `errors.go`, with no check of its own;
  - replace `reloader.go` with `configvalue.Open` over whichever form of each setting is set, using the existing key pair and pool parse, check and describe functions (now taking `T` rather than `*T`) and the existing record names ("tls server key pair", "tls client key pair", "tls client CAs", "tls CAs") as `Name`, with per-source key labels as `Attrs` (`cert_file` and `key_file` with paths for the deprecated form, `cert` and `key` with a path or `inline` for the new form, and likewise for the CA keys);
  - drop the paths from the opening wraps and name the keys read instead (`loading key pair from cert and key: %w`, or `cert_file and key_file`, and the same for `ca`, `ca_file`, `client_ca` and `client_ca_file`).

  Verify `reloader.go` is gone, the parse functions moved to the file of the idea they serve, a missing key file's error names both the certificate and key paths, and a new assertion in the first-load log test finds `cert_file` and `key_file` on the record (no current test checks attribute keys).
- [ ] 3.3 Update the tests:
  - replace config-set intervals with the option;
  - rewrite "A negative interval" for both sides as a build failure;
  - add tests for "An interval set when building" and "A client CA file with an interval set when building";
  - add tests for every scenario of "TLS material can be given inline, by URI or by a deprecated path" and "A setting given in both forms fails validation", building configs with `configvalue.Literal` and `configvalue.FromPath`.

  tlsconfig's tests don't load through configloader, and its go.mod stays free of configloader. Verify the tests run and pass with `-v`.
- [ ] 3.4 Update `tls/tlsconfig/README.md` and `docs/tls.md`:
  - README Configuration rows: add `cert`, `key`, `ca` and `client_ca`; mark the `_file` rows deprecated; remove `reload_interval`.
  - README Exported Members: gain the options and `ErrSetTwice`; lose `DefaultReloadInterval`; note `ErrNegativeReloadInterval` as an alias.
  - README examples: move to `file:` URIs and drop `reload_interval = "1m"`.
  - README env-name lists at lines 114 and 190: drop `MY_SVC_REDIS_TLS_RELOAD_INTERVAL` and `MY_SVC_HTTP_TLS_RELOAD_INTERVAL`, and add the new keys' env names.
  - README line 114's sentence about configloader's read-once `_FILE` twin: rewrite around configvalue.
  - `docs/tls.md`: the module-split paragraph and "Rotation" point at configvalue, recording why a shared module is now worth it.

  Verify `grep -in reload_interval` over both files finds only migration notes.
- [ ] 3.5 Require the published configvalue in `tls/tlsconfig/go.mod` once configvalue 0.1.0 is released; verify `GOWORK=off go build ./...` passes
- [ ] 3.6 Bump `tls/tlsconfig/VERSION` minor (0.1.1 to 0.2.0)
- [ ] 3.7 Run the verification chain on `tls/tlsconfig`; verify each step passes

## 4. http/httpserver (waits for tlsconfig's release before its go.mod can require it)

- [ ] 4.1 Add a per-build Provider option beside `WithName` that sets the TLS reload interval and passes it to `TLSConfig`; verify `go build ./...` passes
- [ ] 4.2 Update the tests:
  - rewrite `tlsServer` in `server_test.go` to set the interval through the new option, and fix tests that assign string paths to the TLS file fields;
  - add tests for every scenario of "The TLS reload interval is developer wiring";
  - add tests for every scenario of "A server's TLS settings load without reading files" in `config_test.go`, through its existing `configloader.Load` helper.

  Verify they run and pass with `-v`.
- [ ] 4.3 Update `http/httpserver/README.md`: the new option in Exported Members, a usage note on setting it for fx-built servers through a decoration, and the TLS env names at line 166 (the new keys beside the deprecated `_FILE` ones); verify the README tables are consistent
- [ ] 4.4 Require the published tlsconfig 0.2.0 in `http/httpserver/go.mod` once it's released, and the published configvalue 0.1.0 directly, since `helpers_test.go` imports it; verify `GOWORK=off go build ./... && GOWORK=off go test ./...` passes
- [ ] 4.5 Bump `http/httpserver/VERSION` minor (0.2.0 to 0.3.0)
- [ ] 4.6 Run the verification chain on `http/httpserver`; verify each step passes

## 5. telemetry (waits for tlsconfig's release before its go.mod can require it)

- [ ] 5.1 Fix any test that assigns a string to a TLS file field or sets `ReloadInterval`; verify `go test ./...` passes against the workspace tlsconfig
- [ ] 5.2 Update `telemetry/README.md`:
  - a migration note: `headers` entries can no longer come from `_FILE` variables (such as `MY_SVC_TELEMETRY_HEADERS_AUTHORIZATION_FILE`); set them in the config file, or override an entry the file defines through its env name;
  - TLS rows or env names, wherever they list the old keys.

  Verify the note is present and the README tables are consistent.
- [ ] 5.3 Require the published tlsconfig 0.2.0 in `telemetry/go.mod` once it's released, and the published configvalue 0.1.0 directly, since `config_test.go` and `trace/helpers_test.go` import it; verify `GOWORK=off go build ./... && GOWORK=off go test ./...` passes
- [ ] 5.4 Bump `telemetry/VERSION` minor (0.2.0 to 0.3.0), since its go.mod raises a requirement to a higher minor
- [ ] 5.5 Run the verification chain on `telemetry`; verify each step passes

## 6. Integration

- [ ] 6.1 Run `go test -short ./...` across every module in `go.work`; if it fails, fix it, then repeat the affected module's verification chain and this sweep until both pass

## 7. Changes after apply (design.md, "Changes after apply")

- [x] 7.1 Add `Bytes`, `Int` and `Float` to configvalue, decoding `int` and `float64` literals and file contents and giving int and float64 literal sources their text; test them, valid and bad, and list them in the README
- [ ] 7.2 Add configloader's hook that turns a number or boolean from the config file into text for a struct that decodes itself from text, leaving numeric kinds such as `slog.Level` alone; test both scenarios of "Numbers in the file reach text-decoded structs as text" and an `Int`, `Float` and `Bytes` load; note it in the configloader and configvalue READMEs
- [ ] 7.3 Remove tlsconfig's `CertFile`, `KeyFile`, `CAFile` and `ClientCAFile`, `ErrSetTwice` and the `setting` type; label records by `cert`, `key`, `ca` and `client_ca`; move every test to the `Value` fields; test "A removed _file key in the config file" in httpserver; drop the deprecated keys from the tlsconfig, httpserver and telemetry READMEs and `docs/tls.md`, with migration notes
- [ ] 7.4 Check a negative reload interval in both `TLSConfig` methods before opening anything, and test "A negative interval with nothing to read"
- [ ] 7.5 Re-run the verification chain on configvalue, configloader, tlsconfig, httpserver and telemetry, then the short sweep

## Workflow follow-up

- Release in tiers, one PR per tier: configvalue; then configloader and tlsconfig; then httpserver and telemetry.
- At archive, record in design.md what actually happened, and roll the remaining rationale into `docs/config.md` and `docs/tls.md`.
