# Tasks

Three tiers, one pull request each (design Decision 8 and Migration Plan): `config/configsize`; then httprouter,
httpbroadcast, cache, password and grpcserver once configsize 0.1.0 is published; then cachetiered once tier 2's cache
is published. The change archives on tier 3's branch.

In README Configuration tables, a size field's Type cell is configsize.Bytes, without backticks, as httpbroadcast's
already writes configvalue.String. Modules whose go.mod doesn't already require configloader (httpbroadcast, cache,
cachetiered, password) decode test values with `(*configsize.Bytes).UnmarshalText` and gain no configloader
requirement.

## 1. config/configsize (tier 1)

- [x] 1.1 Create `config/configsize/` with a `go.mod` for `go.saifmahmud.name/pkg/config/configsize` (go directive
  from `.go-version`, requiring github.com/dustin/go-humanize at v1.1.0 or later, plus testify, and
  config/configloader and config/configvalidator for tests), a `VERSION` of 0.1.0 and a `Makefile` including
  `make/module.mk`, and run `make gowork`. Done when `go build ./...` passes and `go.work` lists the module.
- [x] 1.2 `configsize.go`: the package doc, `type Bytes int64`, the typed unit constants `KB` to `TB` and `KiB` to
  `TiB` (design Decision 3), `ErrInvalidSize`, and `(*Bytes).UnmarshalText` over `humanize.ParseBigBytes`, refusing a
  comma before parsing and a result that isn't an int64 after it (Decision 6). Test "Sizes decode from text with SI
  and IEC units", "A fraction rounds down to whole bytes" and "Text that isn't a size fails" table-driven, including
  empty text failing, `8EiB` failing and `7EiB` decoding. Done when the tests run and pass.
- [x] 1.3 `configsize_test.go`: test "Sizes load through configloader as text or numbers" with a config struct
  holding a `Bytes` field, loaded from a file with a number, from a file with `2MiB` and from the environment, plus
  `lots` failing with `configloader.ErrUndecodableValue` and an error text that doesn't contain it. Test "Validation
  checks a size as bytes" with a field tagged `validate:"lte=1048576"` loaded from `2MiB` and from `1MiB`. Done when
  the tests run and pass.
- [x] 1.4 `config/configsize/README.md`: overview; a Configuration section saying the module has no Config of its own
  and listing the accepted text (SI and IEC units, short forms, case, fractions, and the empty, comma and sign
  refusals); Exported Members for `Bytes`, `Bytes.UnmarshalText`, every unit constant and `ErrInvalidSize`; and Usage
  with a Standalone subsection (decoding text into a `Bytes`) and a With fx subsection (a Config field of type `Bytes`
  loaded through `configloader.Provide`, with its YAML). Add the `config/configsize` row to the root README's Modules
  table, in alphabetical order. Done when every exported symbol has a row and the tables have even columns.
- [x] 1.5 Verification on `config/configsize`: `make -C config/configsize fix`, `make -C config/configsize lint`,
  `make -C config/configsize test` (race), `make -C config/configsize vulncheck`. Done when all four pass.
- [x] 1.6 `make sweep` across every module. If it fails, fix and repeat 1.5 and 1.6 until it passes.

## 2. httprouter (tier 2, waits for configsize 0.1.0 to be published)

- [x] 2.1 `config.go`: `Config.BodyLimit` and `DefaultBodyLimit` become `configsize.Bytes`, the default written
  `configsize.MiB`; convert where the limit reaches Echo. Test "The body limit is a size", loading `body_limit: 2KiB`
  through configloader as the existing config tests do, with a 2048-byte body reaching the handler and a 2049-byte one
  getting a 413. Done when the new test and the existing suite run and pass.
- [x] 2.2 `http/httprouter/README.md`: the `body_limit` row's Type becomes configsize.Bytes and its description says
  it takes a size such as 1MiB or 1048576, with MB = 10^6 and MiB = 2^20; the Exported Members row for
  `DefaultBodyLimit` reflects its type. Done when the tables have even columns.
- [x] 2.3 Bump `http/httprouter/VERSION` from 0.13.0 to 0.14.0 (minor: breaking change before 1.0, new requirement).
- [x] 2.4 Verification on `http/httprouter`: `fix`, `lint`, `test` (race), `vulncheck`. Done when all four pass.

## 3. httpbroadcast (tier 2, waits for configsize 0.1.0 to be published)

- [x] 3.1 `config.go`, `subscriber.go`: `SubscribeConfig.BodyLimit` and `DefaultBodyLimit` become `configsize.Bytes`,
  the default written `configsize.MiB`; convert where the limit reaches `http.MaxBytesReader`. Test "The frame size
  limit is a size" with a subscription whose limit is decoded from `1KiB` by `UnmarshalText`, answering 413 to a larger
  frame. Done when the new test and the existing suite run and pass.
- [x] 3.2 `http/httpbroadcast/README.md`: the `subscribe.body_limit` row's Type becomes configsize.Bytes and its
  description says it takes a size; the `DefaultBodyLimit` row reflects its type. Done when the tables have even
  columns.
- [x] 3.3 Bump `http/httpbroadcast/VERSION` from 0.2.0 to 0.3.0 (minor: breaking change before 1.0, new requirement).
- [x] 3.4 Verification on `http/httpbroadcast`: `fix`, `lint`, `test` (race), `vulncheck`. Done when all four pass.

## 4. cache (tier 2, waits for configsize 0.1.0 to be published)

- [x] 4.1 `config.go`, `memory.go`: `MemoryConfig.MaxBytes` becomes `MaxSize` (`max_size`), `DefaultMaxBytes`
  becomes `DefaultMaxSize`, both `configsize.Bytes`, the default written `64 * configsize.MiB`; rename the unexported
  resolver to match (design Decision 7). Update the existing tests, including the `memory.limiter.max_size` key a
  negative budget is reported under. Test the modified "The memory store keeps values within a byte budget" with an
  instance whose budget is decoded from `1KiB` by `UnmarshalText` evicting. Done when the tests run and pass.
- [x] 4.2 `cache/README.md`: the overview at line 7 names `DefaultMaxSize`; the Configuration table's budget row
  becomes `max_size` with Type configsize.Bytes, and the YAML uses it with a size; the "Upgrading from mode" paragraph
  at line 9 keeps the historical `memory.max_bytes` and moves it to `memory.<name>.max_size`; a new upgrade note says
  `memory.<name>.max_bytes` is now `memory.<name>.max_size`, environment variable included, and that a stale variable is
  ignored; Exported Members rename `MemoryConfig.MaxSize` and
  `DefaultMaxSize`. `docs/cache.md` line 25: keep the historical `memory.max_bytes`, and change only its target to
  `memory.<name>.max_size` and `DefaultMaxBytes` to `DefaultMaxSize`. Done when every renamed symbol has its row and
  the tables have even columns.
- [x] 4.3 Bump `cache/VERSION` from 0.4.0 to 0.5.0 (minor: breaking change before 1.0, new requirement).
- [x] 4.4 Verification on `cache`: `fix`, `lint`, `test` (race), `vulncheck`. Done when all four pass.

## 5. password (tier 2, waits for configsize 0.1.0 to be published)

- [x] 5.1 `config.go`: `Config.MemoryBytes` becomes `Memory` (`memory`), `DefaultMemoryBytes` becomes
  `DefaultMemory`, both `configsize.Bytes`, the default written `64 * configsize.MiB`, keeping the
  `eq=0|gte=8388608,lte=1073741824` tag in bytes (design Decisions 3 and 7). Update the existing tests and helpers.
  Test "Memory is a size" with values decoded by `UnmarshalText`: `8MiB`, with iterations and parallelism at 1 to keep
  the suite fast, gives hashes carrying 8 MiB, and `8MB` fails validation under `memory`. Done when the tests run and
  pass.
- [x] 5.2 `password/README.md`: the Configuration table's row becomes `memory` with Type configsize.Bytes, and the YAML
  and sizing paragraph use it with a size; the usage example at line 64 becomes `password.Config{Memory: 32 *
  configsize.MiB}`; Test Helpers at lines 86 and 90 name `memory` and `Memory`; an upgrade note says `memory_bytes` is
  now `memory`, environment variable included, and that a stale variable is ignored; Exported Members rename
  `Config.Memory` and `DefaultMemory`. Done when every renamed symbol has its row and the tables have even columns.
- [x] 5.3 Bump `password/VERSION` from 0.1.0 to 0.2.0 (minor: breaking change before 1.0, new requirement).
- [x] 5.4 Verification on `password`: `fix`, `lint`, `test` (race), `vulncheck`. Done when all four pass.

## 6. grpcserver (tier 2, waits for configsize 0.1.0 to be published)

- [x] 6.1 `config.go`, `provider.go`: `Config.MaxMessageBytes` becomes `MaxMessageSize` (`max_message_size`),
  `DefaultMaxMessageBytes` becomes `DefaultMaxMessageSize`, both `configsize.Bytes`, the default written
  `4 * configsize.MiB`; clamp to `math.MaxInt` before converting to `int` for `connecthttp.WithReadMaxBytes` (design
  Risks). Update the existing tests to the new key and names. Test the renamed "Messages over max_message_size are
  refused" with `max_message_size: 1KiB` loaded through configloader, and the modified "The request span is named after
  the procedure" and "Names and config are checked" scenarios under the new key. Done when the tests run and pass.
- [x] 6.2 `grpc/grpcserver/README.md`: the Configuration table's row becomes `max_message_size` with Type
  configsize.Bytes, and the TOML example uses it with a size; an upgrade note says `max_message_bytes` is now
  `max_message_size`, environment variable included, and that a stale variable is ignored; Exported Members rename
  `DefaultMaxMessageSize` and update the `Config.Validate` row. Done when every renamed symbol has its row and the
  tables have even columns.
- [x] 6.3 Bump `grpc/grpcserver/VERSION` from 0.1.0 to 0.2.0 (minor: breaking change before 1.0, new requirement).
- [x] 6.4 Verification on `grpc/grpcserver`: `fix`, `lint`, `test` (race), `vulncheck`. Done when all four pass.

## 7. Tier 2 sweep

- [x] 7.1 `make sweep` across every module. It fails only in cachetiered until tier 3 (design Risks); any other
  failure is fixed and the touched module's verification repeated. Done when that is the only failure.

## 8. cachetiered (tier 3, waits for cache 0.5.0 to be published)

- [x] 8.1 Raise `cache/cachetiered/go.mod` to cache v0.5.0 and add configsize. `config.go`, `store.go`:
  `Config.MaxBytes` becomes `MaxSize` (`max_size`), a `configsize.Bytes`, passed to `cache.MemoryConfig.MaxSize` for
  L1, with the godoc naming `cache.DefaultMaxSize`. Update the existing tests. Test "L1's budget is a size" with a
  budget decoded from `1KiB` by `UnmarshalText`, observing L1 by changing L2 behind the store's back, as the existing
  L2-hit test does. Done when the tests run and pass.
- [x] 8.2 `cache/cachetiered/README.md`: the Configuration table's row becomes `max_size` with Type configsize.Bytes,
  and the YAML uses it with a size; an upgrade note says `tiered.<name>.max_bytes` is now `tiered.<name>.max_size`,
  environment variable included, and that a stale variable is ignored; Exported Members rename `Config.MaxSize`. Done
  when every renamed symbol has its row and the tables have even columns.
- [x] 8.3 Bump `cache/cachetiered/VERSION` from 0.3.0 to 0.4.0 (minor: breaking change before 1.0, a raised sibling
  requirement, new requirement).
- [x] 8.4 Verification on `cache/cachetiered`: `fix`, `lint`, `test` (race), `vulncheck`. Done when all four pass.
- [x] 8.5 `openspec/config.yaml`: add Saif's approved line to the "Config vs developer-time wiring" block, after the
  configvalue bullets (design Decision 7). Done when `openspec validate add-configsize --strict` still passes and the
  line reads exactly as approved.
- [x] 8.6 `make sweep` across every module. If it fails, fix and repeat the touched module's verification and 8.6 until
  it passes.

## 9. Review fixes (tier 1, round 1)

- [x] 9.1 `configsize.go`: parse with `humanize.ParseBigBytes` and refuse a result that isn't an int64, the comma
  guard still first. Cases `1.005KB` (1005), `1.001GB` (1001000000) and `7.9999999999999999EiB`
  (9223372036854775692) in `TestUnmarshalTextRoundsFractionsDown`. design.md Decisions 4 and 6 name `ParseBigBytes`.
- [x] 9.2 `config/configsize/README.md`: a gte=0 tag on the field, not any validate tag, rejects a negative number in
  the file.
- [x] 9.3 design.md Decision 2: say which configvalue path opens a Bytes `Literal` default, without adding
  `MarshalText`.
- [x] 9.4 `configsize.go`: the package doc links `[Bytes]` and the constants' comment `[MiB]`.
- [x] 9.5 Re-run 1.5 and 1.6.

## 10. Review fixes (tier 2, round 1)

- [x] 10.1 `cache/README.md`: the 0.5.0 upgrade note says a stale environment variable is ignored and the instance
  keeps the budget its file entry, or the app's defaults, gives it.
- [x] 10.2 `http/httpbroadcast/config.go`: the `bodyLimit` godoc links `[DefaultBodyLimit]`.
- [x] 10.3 Re-run `fix` and `lint` on cache and httpbroadcast, and `openspec validate add-configsize --strict`.

## Workflow follow-up

- Before archiving on tier 3's branch, record in design.md what actually happened, and roll Decisions 1 to 6 into a
  "Byte sizes" section of `docs/config.md` (design Docs rollup).
