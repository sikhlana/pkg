# Design

## Context

The backlog lives in memory as `code-smell-backlog` (2026-10-20). A read-only sweep on 2026-12-08 against main at 5158840 confirmed each item below with its current file and line; item numbers follow that sweep. Item 1 (gorelease reporting a parent cancel as a rule failure) is already fixed and isn't carried.

Constraints the review surfaced: `make sweep` runs in workspace mode, so a tier-one module's change is seen by tier-two modules' tests before they're updated (kernel asserts `"checking runners: no runners"` exactly; amqpclient's config test builds a client config with `ca` and `insecure_skip_verify`). tlsconfig doesn't import configvalidator; its server reports `ErrClientCAUnused` as a bare sentinel. log's `handler_test.go` asserts zero allocations per record.

## Goals / Non-Goals

**Goals:** every documented failure matchable with `errors.Is`; no copied helpers between config modules; READMEs that match the code; the constitution's error and declaration rules met; the tier-one sweep green.

**Non-Goals**, each with its reason:

- log's `hasDuplicateGroups` and `duplicateGroups` stay split: a `slog.Record` isn't a slice, and merging them over an `iter.Seq` costs 17 allocations per record on a path the zero-alloc test guards (measured in review).
- tools/release keeps its two GitHub adapters: they implement different interfaces (`Releases`, `Tracker`) with their own mocks and share only a constructor over the already-shared `repository.Parse`.
- configvalue's "1 MiB" text stays written out: the limit appears in prose in several places and nobody changes it.
- telemetry's `sync.Once` sink, the `enabledErr` names and tools/release's `check.module` repack: judged fine on a second look.
- tools/release's `serialGuard` keeps its 20ms sleep. `testing/synctest` can't host `publish.Run`: `parallel.Map`'s pond `pool.Stop` submits to pond's process-wide default pool, so a run inside a bubble crashes with `sync: WaitGroup.Add called from inside and outside synctest bubble`. A channel barrier can't prove calls didn't overlap without a timeout, since serial code never makes a second call while the first is held.

## Decisions

### 1. kernelrun's sentinels keep their messages

Both are matched through `Is` methods on unexported error types, so no message changes. The existing panic error gains `Is(ErrPanicked)`; its text (`running <name>: panic: <value>`) and the stack logging stay. A new unexported `checkError{err}` replaces `fmt.Errorf("checking runners: %w", err)`: `Error()` returns `"checking runners: " + err.Error()`, `Is(target)` reports `target == ErrCheck`, and `Unwrap()` returns `err`, so both `ErrCheck` and the specific check sentinel match and kernel's exact-text test still passes in the tier-one sweep. kernel then tests `errors.Is(err, kernelrun.ErrCheck)`. `TestProvideRunnerRejectsARepeatedResultTag` asserts the error says `building the app` and carries fx's result-tag message, since there's no sentinel for it.

### 2. configloader's sentinels cover each failure's whole class

- `ErrUnsupportedFormat`: both the `fileError` branch (an extension viper lists but has no decoder for, like `.ini`) and `viper.UnsupportedConfigError` (an extension it doesn't know, like `.xyz`).
- `ErrUndecodableValue`: `decode()` wraps the unmarshal error when it holds the scrubbed hook's error (durations, text-decoded types), a `*mapstructure.ParseError` (numbers, bools) or a `*mapstructure.UnconvertibleTypeError`; still never containing the value.
- `ErrUnexportedEmbedded` and `ErrInvalidEntryName`: the existing messages become `"%w: ..."`-shaped.

### 3. One entry-name rule

configvalidator exports `EntryName(reflect.Value) string` and `HasTagOption(reflect.StructField, option string) bool`, the functions configloader copies today; configloader calls them, and docs/config.md names them where it says key rules come from configvalidator. Exporting from configvalidator keeps the dependency direction configloader already has.

### 4. tlsconfig's client CA

`ClientConfig.Validate` rejects `ca` set with `insecure_skip_verify` true with the bare `ErrCAUnused`, exactly as the server returns `ErrClientCAUnused`; the section key comes from configvalidator's `ValidateField` in the module embedding it, as for every tlsconfig failure. With that check in place, the `&& !c.InsecureSkipVerify` guard on `c.CA.IsSet()` in `client.go` can't be reached and goes. The shared prologue becomes one unexported function both halves call. amqpclient's test case "several IP addresses with a CA and verification skipped" drops its CA, so it passes against both tlsconfig versions; amqpclient's `verifiesWithCA` and its README's "insecure_skip_verify off" wording become redundant once it requires tlsconfig 0.4.0, a later simplification noted here, not done now.

### 5. telemetry's invoke

The comment on `fx.Invoke(func(ErrorSink){})` says what it does: it forces the sink to be built and installed when no signal depends on it. The flush-before-uninstall ordering comes from each signal's `ErrorSink` Params field. The backlog's "revisit when metrics adds a second signal" has fired (metric exists) and changes nothing: the invoke is still needed for an app that lists `telemetry.Module` with neither signal.

### 6. tools/release

`pathTakes` and `majorMismatch` share one helper. `serialGuard` stays timed; Non-Goals says why.

## Risks / Trade-offs

- [A deployed client config with both `ca` and `insecure_skip_verify` stops loading after the upgrade] → the README and release notes name it; the fix is deleting one key. Pre-1.0 minor.
- [Many modules in one change] → two tiers, each module's own verification chain, and a review per pull request.

## Migration Plan

1. Pull request 1: kernelrun, configvalidator, tlsconfig, amqpclient, telemetry, cli, tools/release.
2. Pull request 2, once kernelrun/v0.6.0 and configvalidator/v0.4.0 are tagged: kernel and configloader, and the archive.
3. Later, outside this change: amqpclient requires tlsconfig 0.4.0 and drops `verifiesWithCA`.

## Review fixes

Round 1 of the implementation review (2026-12-09) found only nits, fixed in tier one (task 1.9):

1. configvalidator's `EntryName` returns "" for the zero `reflect.Value` rather than panicking, with a test case.
2. amqpclient's "several IP addresses with verification skipped" case is deleted: without its CA it duplicated the system-roots case. The CA-and-skip case returns with `ErrCAUnused` when amqpclient requires tlsconfig 0.4.0.
3. kernelrun's `ErrCheck` reads "runner check failed", a claim rather than a gerund; `checkError` still reads "checking runners: <cause>", so kernel's exact-text test is unaffected.
4. cli's shared test helpers, `reexec` and `quietCommand`, live in `helpers_test.go`.
5. The tlsconfig spec delta says "a CA", inline or a file, matching `ClientConfig.Validate`.
6. telemetry's README gains the `Params.Lifecycle` rows for trace and metric.
7. proposal.md no longer promises a deterministic `serialGuard`, per the Non-Goals entry.

Round 1 of the tier-two review (2026-12-09), fixed in task 2.4:

1. configloader's `ErrUndecodableValue` covers every value-decoding failure, not three listed error types: a scalar given for a section (`http: hunter2`) and a map given for an array, which mapstructure reports as plain errors, now match it too. `decode` walks the error tree and counts any `*mapstructure.DecodeError` except mapstructure's own key checks (invalid keys, unset fields), which have no type and are told apart by their text. The scrubbed hook's error went back to a plain error, since nothing needs its type now.
2. Both `ErrUnsupportedFormat` paths read alike, naming the extension as written (`extension .YAML`, since viper's check is case-sensitive) or `no extension`.
3. kernel's `New` panics with `kernel: New: Options.Format: ...`, the constitution's `pkg: Func:` shape.
4. A doc comment in configloader's `file.go` is rewrapped at 120 columns.

Round 2 of the tier-two review (2026-12-09), fixed in task 2.5:

1. An unknown key below a section `checkUnknownKeys` leaves to decoding, such as one in a type that contains itself (`next.next.bogus`), matches `ErrUnknownKeys` rather than coming back as mapstructure's bare "has invalid keys" error. `decode` gathers every field failure's cause once and classifies them: any that isn't a key check makes `ErrUndecodableValue`, and otherwise an invalid-keys check, with unknown keys not allowed, makes `ErrUnknownKeys`.
2. The test for that case asserts `ErrUnknownKeys` and not `ErrUndecodableValue`, so a rewording of mapstructure's key-check text, which `keyCheck` relies on, fails the suite.

## Outcome

Shipped in two pull requests: sikhlana/pkg#105 (tier one: kernelrun 0.6.0, configvalidator 0.4.0, tlsconfig 0.4.0, amqpclient 0.1.1, telemetry 0.6.1, cli 0.5.1, tools/release; merged 2026-12-09) and the pull request that archives this change (tier two: kernel 0.6.0, configloader 0.5.0).

Deviations from the reviewed proposal, each recorded above: `serialGuard` stays timed (Saif's call; synctest can't run with the release tool's pond pool); `ErrCheck`'s message is "runner check failed" while check failures still read "checking runners: ..."; tlsconfig's client `Validate` reports every problem at once; `ErrUndecodableValue` covers every per-field decode failure mapstructure reports except its key checks, and an unknown key below a self-referential type now matches `ErrUnknownKeys`; `ErrUnsupportedFormat` reads "extension .xyz" or "no extension".

Open follow-ups:

- amqpclient requires tlsconfig 0.4.0 and drops `verifiesWithCA` and its README's "insecure_skip_verify off" wording (Migration Plan step 3).
- Not acted on in review, all developer mistakes or unreachable: a runner returning a nested `kernelrun.Run`'s check error is logged as a check failure; `,remain` on a non-map field panics inside mapstructure; mapstructure's type-shape errors for a misdeclared config type read as `ErrUndecodableValue`; a filename ending in a bare dot reads "no extension".
