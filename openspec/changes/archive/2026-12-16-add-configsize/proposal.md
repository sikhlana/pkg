# Proposal

## Why

Operators set byte sizes (body limits, cache budgets, argon2 memory, gRPC message limits) as raw byte counts, so a
64 MiB budget is written `67108864` and a mistyped digit goes unnoticed. Letting them write `64MiB` or `64MB` removes
the arithmetic. With a unit in the value, the `_bytes` suffix on three keys no longer describes them, so those keys get
renamed in the same change.

## What Changes

- New module `config/configsize`: a byte-size config field type that decodes text such as `64MiB`, `64MB`, `64Mi` or
  `67108864`. MB, GB and so on are SI (powers of 1000); MiB, GiB and so on are IEC (powers of 1024). A number in a
  config file still decodes as that many bytes, so existing values keep loading.
- Every operator-facing byte size takes the new type: httprouter's `body_limit`, httpbroadcast's
  `subscribe.body_limit`, cache's `memory.<name>.max_bytes`, cachetiered's `tiered.<name>.max_bytes`, password's
  `memory_bytes` and grpcserver's `max_message_bytes`.
- **BREAKING** (operator config): keys ending in `_bytes` are renamed. cache's and cachetiered's `max_bytes` become
  `max_size`, password's `memory_bytes` becomes `memory`, and grpcserver's `max_message_bytes` becomes
  `max_message_size`. `body_limit` keeps its name. An old key left in a config file fails startup, because
  configloader rejects file keys that match no field, unless the app sets `AllowUnknownKeys`, which only logs it. An old
  environment variable is never read at all, so its value is silently dropped and the default applies. Each touched
  README says what to rename.
- **BREAKING** (Go API): those Config fields change type to the new size type, and the fields and their `Default*`
  constants are renamed to match their keys: `MemoryConfig.MaxSize` and `DefaultMaxSize` (cache), `Config.MaxSize`
  (cachetiered), `Config.Memory` and `DefaultMemory` (password), `Config.MaxMessageSize` and `DefaultMaxMessageSize`
  (grpcserver). httprouter's and httpbroadcast's `BodyLimit` and `DefaultBodyLimit` keep their names and change type.

## Capabilities

### New Capabilities

- `configsize`: decoding byte sizes from operator config text, with SI and IEC units, and how they are validated.

### Modified Capabilities

- `httprouter`: `body_limit` takes a size.
- `httpbroadcast`: `subscribe.body_limit` takes a size.
- `cache`: a memory instance's budget is set by `max_size`, which takes a size.
- `cachetiered`: L1's budget is set by `max_size`, which takes a size.
- `password`: `memory` takes a size.
- `grpcserver`: the message limit is set by `max_message_size`, which takes a size. Its requirement is renamed after
  the key.

## Impact

- `config/configsize` (new, 0.1.0): a plain type with unit constants and an exported sentinel. It's a utility package
  with no fx wiring: no Module, no Config, no runner. New dependency: `github.com/dustin/go-humanize`.
- `http/httprouter`: exported API changes (`Config.BodyLimit` and `DefaultBodyLimit` change type).
- `http/httpbroadcast`: exported API changes (`SubscribeConfig.BodyLimit` and `DefaultBodyLimit` change type).
- `cache`: exported API changes (`MemoryConfig.MaxBytes` becomes `MaxSize`, `DefaultMaxBytes` becomes
  `DefaultMaxSize`, both of the new type); operator key renamed.
- `cache/cachetiered`: exported API changes (`Config.MaxBytes` becomes `MaxSize`, of the new type); operator key
  renamed. It builds L1 from cache's renamed `MemoryConfig.MaxSize`, so it releases after cache.
- `password`: exported API changes (`Config.MemoryBytes` becomes `Memory`, `DefaultMemoryBytes` becomes
  `DefaultMemory`, both of the new type); operator key renamed.
- `grpc/grpcserver`: exported API changes (`Config.MaxMessageBytes` becomes `MaxMessageSize`,
  `DefaultMaxMessageBytes` becomes `DefaultMaxMessageSize`, both of the new type); operator key renamed.
- `config/configloader`: unchanged. Its existing text-decoding hook already hands string values to any type that
  decodes itself from text.
- Docs: each touched module's README, `docs/cache.md`, the root README's Modules table, a "Byte sizes" section in
  `docs/config.md` at archive, and one line in the constitution (`openspec/config.yaml`).
