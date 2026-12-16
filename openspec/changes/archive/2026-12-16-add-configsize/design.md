# Design

## Context

See proposal.md for why. The constraints that shape the approach:

- configloader decodes through a fixed chain of mapstructure hooks. The text hook is wrapped in `scrubbed`, so a
  failure names the target type and never echoes the value, and it hands a string to any type whose pointer implements
  `encoding.TextUnmarshaler`. `scalarToText` turns a number into text only when the target is a struct. A number headed
  for a named integer type therefore decodes directly. Released configloader v0.4.0 already has both hooks.
- configvalidator runs go-playground's tags, which compare an integer field by its kind, not its named type.
  `DecodesText` only stops the tag pass from looking inside such a value; it doesn't skip the field's own tags.
- The six byte-size fields are plain `int64`, except grpcserver's `int`. They're validated with `gte=0`, password's
  with `eq=0|gte=8388608,lte=1073741824`, and httpbroadcast's and cachetiered's by hand or not at all.
- CI builds every module with `GOWORK=off` against its siblings' published versions, so a new module has to be
  released before anything can require it.

## Goals / Non-Goals

**Goals:**

- One type for every operator-facing byte size, so all of them accept the same text.
- A number in a config file keeps meaning that many bytes.
- Existing validate tags keep working unchanged, still in bytes.

**Non-Goals:**

- Formatting a size back to text: no `String` and no `MarshalText` until something prints a config.
- Showing sizes with units in validation messages, which keep reporting the bound in bytes.
- Keeping the old `_bytes` keys working as aliases.
- Renaming `body_limit`, or any key that isn't a byte size.
- Byte sizes that aren't operator config, such as cache's 1024-byte key limit or password's input limits.

## Decisions

### 1. A field type, not a configloader-wide hook

The size parsing lives in a type that each byte-size field declares. That way only fields that are byte sizes accept
units.

- Rejected: a configloader hook that parses size text into every integer field. No module's API would change, but
  `queue_size: 16MiB` or `port: 1k` would load without complaint.
- Rejected: marking size fields with a struct tag. mapstructure hooks see types and values, never tags.

### 2. Its own module, `config/configsize`

A new module in the config group, named by the `<group>/<group><name>` rule.

- Rejected: putting the type in configvalue. Its job is literal-or-file values, and every configvalue consumer,
  configloader among them, would pull in the parsing library. `configvalue.Value[configsize.Bytes]` still works if
  someone ever wants a size read from a file, since `*Bytes` decodes text: `Value.Open` opens an operator's text and a
  `configvalue.Literal` default alike. Only configvalue's package-level `Open`, which reads every source's bytes,
  refuses a `Literal` Bytes source, since a literal's bytes come from a `MarshalText` Bytes doesn't have, and that
  stays a non-goal.
- Rejected: putting the type in configloader. Every module with a size field would then import viper's dependency
  tree.

### 3. `type Bytes int64`

Bytes is a named int64 with a pointer-receiver `UnmarshalText`, the decode-method exception the constitution allows,
as `slog.Level` has. Being an int64 underneath keeps three things working without any other module changing:

- a number in a config file decodes directly;
- `gte`, `lte` and `eq` tags compare the byte count;
- callers convert it with `int64(b)`.

The package also exports typed unit constants, `KB` to `TB` and `KiB` to `TiB`, so defaults read
`DefaultBodyLimit = configsize.MiB`. A struct type was rejected: tags would stop applying, and `scalarToText` would
turn every number into text first.

### 4. Parsing with `github.com/dustin/go-humanize`

`humanize.ParseBigBytes` is the parser. It's a v1.x release with no dependencies of its own. It covers the unit
table: SI and IEC suffixes, the short forms `k`, `Ki`, `M`, `Mi` that Kubernetes users write, optional `B`, matching
that ignores case, an optional space before the unit, and fractions. It multiplies exactly, in `big.Rat` arithmetic,
so `1.005KB` is 1005 bytes; its uint64 sibling `ParseBytes` takes any number holding a `.` through float64 and can
land a byte short (1004), or refuse a fraction just below the int64 maximum. Hand-rolling that table, its edge cases
and exact arithmetic is the kind of solved problem the constitution sends to a library.

- Rejected: `github.com/docker/go-units`. Its parsers ignore the `i`: `RAMInBytes` reads both `16MB` and `16MiB` as
  2^24, and `FromHumanSize` reads both as 16 × 10^6.
- Rejected: Kubernetes' `resource.Quantity`. Its units mean the right things, but it has no `B` suffix (`16Mi`) and
  brings in apimachinery's dependency tree.

### 5. SI and IEC units mean what they say

MB = 10^6 and MiB = 2^20, and the same for every other prefix. It's go-humanize's behaviour and Kubernetes', and an
operator gets exactly what they wrote. Saif decided this on 2026-12-16, over the habit where MB means 2^20.

### 6. Guards on top of the parser

`UnmarshalText` refuses two inputs go-humanize would accept, and every refusal wraps `ErrInvalidSize`:

- **A comma anywhere.** go-humanize drops commas as thousands separators, so `1,5GiB`, a decimal comma, would quietly
  load as 15 GiB. Nobody needs thousands separators in config.
- **A value above the int64 maximum.** `ParseBigBytes` returns a `big.Int` of any size, so one that isn't an int64
  is refused.

Other edge cases follow go-humanize:

- Text with a sign, leading space, or an unknown or missing unit after a non-number fails.
- Empty text fails. Weak decoding used to load `""` in a file as 0, the default, and an environment `-1` as -1, which
  validation then rejected. Both now fail decoding instead. Only `body_limit` keeps its key, so only it can meet a
  file's old `""`, for example a Helm value quoted while unset. An empty environment variable is still unset to
  configloader, which never reads it.
- A fraction rounds down to whole bytes, exactly (`1.5KiB` is 1536, `1.005KB` is 1005, `0.5B` is 0, which a field
  reads as its default).
- A negative number in a config file is a number, not text, so it decodes and the field's validation rejects it, as
  it does today.

### 7. Key names, field names and no aliases

The naming rule: drop `_bytes`, and where what's left doesn't say what's being measured, end it with `_size`. That
gives `max_size` (cache, cachetiered), `memory` (password, argon2's own term), `max_message_size` (gRPC's own term,
beside grpcserver's `max_call_duration`). Go fields and `Default*` constants follow their keys. The type change
already breaks the API, so the renames add no further break.

Old keys get no aliases. What an operator sees depends on where the old key is set:

- **In a config file:** startup fails with `ErrUnknownKeys` naming the key, unless the app sets `AllowUnknownKeys`,
  which only logs it at Warn.
- **In an environment variable:** configloader binds a variable only for the keys the struct declares, so the old
  variable is never read, and the field silently takes its default.

cache's `memory.<name>` entries are mostly safe from the silent case: `max_size` is their only key, so an entry exists
only if the file declares it, and there the old key fails. The exception is an entry the app's defaults declare, which
the environment alone can tune. The silent case is the operator break each README's upgrade
note covers (Migration Plan). Saif decided the rename and the names on 2026-12-16, and reconfirmed no aliases the same
day once the silent environment-variable case was known.

The constitution's "Config vs developer-time wiring" block gains one line on tier 3's branch, so the next byte-size
field can't be a plain `int64` named `_bytes`. Saif approved the wording on 2026-12-16: "An operator-facing byte size
is a config/configsize Bytes, so every size takes the same text (64MiB, 64MB); its key names what it measures and
never ends in _bytes."

### 8. Three tiers

1. `config/configsize` 0.1.0.
2. httprouter, httpbroadcast, cache, password and grpcserver, once configsize is published.
3. cachetiered, once tier 2's cache is published. It builds L1 from `cache.MemoryConfig`, whose field is renamed, and
   its godoc names `cache.DefaultMaxSize`.

The change is archived on tier 3's branch.

## Risks / Trade-offs

- [An operator upgrades without renaming a key] → An old key in a config file fails startup with `ErrUnknownKeys`,
  unless the app sets `AllowUnknownKeys`. An old environment variable is silently ignored, and the field takes its
  default: grpcserver's message limit drops to 4 MiB, password's memory reverts to 64 MiB (so stored hashes report that
  they need rehashing), and cachetiered's L1 budget becomes 64 MiB. Each touched README carries an upgrade note naming
  the old and new key and environment variable, and saying a stale variable is ignored.
- [An operator writes `1MB` meaning 1 MiB] → They get 1,000,000 bytes, 4.6% less. That's harmless for every limit
  here, and the README rows say MB is 10^6 and MiB 2^20.
- [Validation messages report bytes when the operator wrote units] → Accepted (see Non-Goals). The violation still
  names the key and the bound.
- [The workspace sweep is red between tiers] → After tier 2, `make sweep` builds cachetiered against cache's working
  tree, where `MemoryConfig.MaxBytes` is gone, until tier 3 lands. CI builds with `GOWORK=off` against published versions,
  so it stays green. rename-connectors accepted the same.
- [grpcserver's connect option takes an `int`] → The size is clamped to `math.MaxInt` before the conversion, which
  changes nothing on 64-bit platforms and keeps 32-bit ones from wrapping, as httppagination already allows for. A lint
  suppression, if gosec still asks for one, cites the clamp.

## Migration Plan

Three pull requests, in tier order (Decision 8), each waiting for the previous tier's release. Apps that upgrade
cache, cachetiered, password or grpcserver past this change rename the key in their config, and the matching
environment variable:

- `memory.<name>.max_bytes` → `memory.<name>.max_size`;
- `tiered.<name>.max_bytes` → `tiered.<name>.max_size`;
- `memory_bytes` → `memory`;
- `max_message_bytes` → `max_message_size`.

Rename the environment variables too: an old one is ignored without a word (Decision 7). Existing numeric values need
no change. To roll back, pin the previous module versions and restore the old keys.

## Review fixes

Implementation review, tier 1, round 1:

1. A decimal size with an SI unit decoded a byte short (`1.005KB` as 1004, `1.001GB` as 1000999999), and
   `7.9999999999999999EiB`, below the int64 maximum, was refused: `ParseBytes` takes a fraction through float64.
   `UnmarshalText` now parses with `ParseBigBytes` and refuses a result that isn't an int64, the comma guard still
   first (Decisions 4 and 6). The three inputs are cases in `TestUnmarshalTextRoundsFractionsDown`, which fail on
   `ParseBytes` and pass on `ParseBigBytes`. Noted, not acted on: `ParseBigBytes` also knows ZB, YB, RB and QB and
   their IEC forms, which `ParseBytes` refused as unknown units. A whole one is past the int64 maximum and fails, so
   only a fraction such as `0.001ZB` decodes, which nobody writes.
2. The README says a gte=0 tag rejects a negative number in the file, rather than any validate tag.
3. Decision 2 says which configvalue path opens a Bytes `Literal` default. The finding expected `Value.Open` to fail
   on one; it opens it, and only the package-level `Open` refuses it, for want of a `MarshalText`, which stays a
   non-goal. No `MarshalText` was added.
4. The package doc links `[Bytes]`, and the constants' comment `[MiB]`.

Implementation review, tier 2, round 1, nits only:

1. cache's 0.5.0 upgrade note said an instance whose environment variable is stale takes the default budget. The
   environment can't create a map entry and `max_size` is a memory instance's only key, so the entry exists only where
   the file or the app's defaults declare it: the note now says the instance keeps the budget they give it.
2. httpbroadcast's touched `bodyLimit` godoc links `[DefaultBodyLimit]`.

Not acted on: the cache README's `memory.<name>.max_size` cell keeps its backticks, as rediscache's README does,
since GitHub drops a bare `<name>`; and the grpcserver, httpbroadcast and cache tests check the plumbing without IEC
boundary cases, which configsize's own tests pin.

Implementation review, tier 3, round 1: clean. Not acted on: cachetiered's `max_size` keeps taking zero or less as
cache's default, as its spec says, rather than failing a negative value as cache's memory section does; and
`TestL1sBudgetIsASize` writes its fixed L2 values as JSON by hand rather than through the put helper.

## What happened

- Shipped in three pull requests, as Decision 8 planned: tier 1, config/configsize 0.1.0 with the proposal (#149);
  tier 2, httprouter 0.14.0, httpbroadcast 0.3.0, cache 0.5.0, password 0.2.0 and grpcserver 0.2.0 (#150); and tier
  3, cachetiered 0.4.0, the constitution line and this archive. The tiers took 2, 1 and 1 review rounds; every fix is
  listed under Review fixes.
- Deviations from the plan: the parser is `ParseBigBytes` rather than `ParseBytes`, after the tier 1 review found
  `ParseBytes` truncating decimal SI sizes. Requiring configsize v0.1.0 also raised configloader to v0.5.0 and
  configvalidator to v0.4.0 in the tier 2 modules that held older ones, which their minor bumps covered.
- proxy.golang.org served a cached 404 for configsize v0.1.0 for about 30 minutes after #149 merged, most likely
  because the version was asked for before its tag existed, so tier 2 worked in workspace mode until it cleared. Tier
  3 asked for cache v0.5.0 only once its tag existed, and the proxy served it at once.
- No open follow-ups. httprouter's README TOML example still writes `body_limit` as a number of bytes, which loads as
  before.

## Docs rollup at archive

Decisions 1 to 6 went into a "Byte sizes" section of `docs/config.md` at archive: a type rather than a hook, its own
module rather than configvalue or configloader, staying an integer kind, go-humanize over go-units and
`resource.Quantity`, SI and IEC units, and the guards and edge cases.
