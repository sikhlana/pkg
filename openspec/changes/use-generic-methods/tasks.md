# Tasks

Two pull requests. Groups 1 to 5 are the first. Groups 6 and 7 are the second, and wait for `cache` 0.8.0 to be released.

Every move follows design decision 4: the method's name and receiver are in its table, the body stays as it is, the godoc starts
with the new name, `[Name]` links in comments follow, and tests call the method. Exported names are in the proposal's table.
Versions are from `main` when this was written. If one has moved on, take the next of the same kind.

Each README of group 2 also gets an "Upgrading to" paragraph for its new version, as httpratelimit's has for 0.3.0: the calls
that changed, before and after. A module's earlier one stays if it has one.

"Verify" means `make fix`, `make lint`, `make test` and `make vulncheck` in the module pass, and it runs as many tests as on
`origin/main`.

## 1. The rule

- [x] 1.1 `openspec/config.yaml`: add the rule after Receivers and reword item 4 of "Choosing how to expose a type", both as
  worded in design decision 1. Done when `openspec instructions tasks --change use-generic-methods` gives the new wording in its
  context.
- [x] 1.2 `docs/layout.md`: a section on why a function on a type is its method, with decision 1's reasons and the exceptions
  that need one. Done when the constitution's pointer to it leads to that section.
- [x] 1.3 `fx/fxwiring`: move `settingsType`, and give decision 2's reason in the godoc of `Settings`, `AsSettings` and
  `FactoriesOf` and in the README's rows, and in `docs/wiring.md`. Done when `git grep -n "can't take type parameters"` finds
  nothing outside `openspec/changes` and the files that 2.3 names.
- [x] 1.4 Bump `fx/fxwiring`'s VERSION as a patch, 0.2.0 to 0.2.1.
- [x] 1.5 Verify `fx/fxwiring`.

## 2. The seven modules whose API changes

- [x] 2.1 `cache`: convert the tests to the six methods first and see them fail to compile, then move `Get`, `Many`, `Pull`,
  `Remember`, `Flexible`, `Update`, `readThrough` and `resolveStore`. The package doc's sentence that typed calls are functions
  and untyped ones methods goes: all of them are the Cache's methods. Done when `make -C cache test` passes.
- [x] 2.2 `cache/README.md`: the rows become Cache.Get, Cache.Many and so on, beside Cache.Put's. The examples, the sentence
  introducing them and the comparison with Laravel Go follow. Done when `make -C cache lint` accepts the README and its examples
  call the methods.
- [x] 2.3 `docs/cache.md` and `docs/rate-limiting.md`: say `Cache.Update` and its like, and drop the reason about type
  parameters from the first and from `cache/README.md`. The root README's line on `docs/rate-limiting.md` follows. Done when
  `git grep -nwE "can't take type parameters|cache\.(Get|Many|Pull|Remember|Flexible|Update)" -- '*.md' ':!openspec'` finds only
  httpauth's README, which 2.8 changes, and in `cache/README.md` the calls its upgrade paragraph names as before and Laravel
  Go's own `cache.Get`.
- [x] 2.4 Bump `cache`'s VERSION as a minor, 0.7.2 to 0.8.0.
- [x] 2.5 `crypt`: the tests, then `EncryptValue`, `DecryptValue`, `SignValue` and `VerifyValue` onto `*Keyring`, and the
  README's rows, examples and sizes paragraph. Bump VERSION as a minor, 0.1.1 to 0.2.0. Done when `make -C crypt test` passes
  and lint accepts the README.
- [x] 2.6 `llm/llmclient`: the tests, then `Structured`, `httpClient` and `check`, and the README's row and example. Bump
  VERSION as a minor, 0.4.3 to 0.5.0. Done when `make -C llm/llmclient test` passes and lint accepts the README.
- [x] 2.7 `http/httpauth`: the tests, then `Keys`, `jwt`'s `Claims` and `Resolve`, and `verifySignature`. Done when
  `make -C http/httpauth test` passes.
- [x] 2.8 `http/httpauth/README.md`: the three rows and every example, the one that caches a lookup with `Remember` included.
  Done when `make -C http/httpauth lint` accepts it.
- [x] 2.9 Bump `http/httpauth`'s VERSION as a minor, 0.2.3 to 0.3.0.
- [x] 2.10 `http/httppagination`: the tests, then `EncodeCursor` as `Cursor.Encode`, `encodePayload`, `encodeIf` and
  `normalise`, and the README's row and its example that calls the router's `Cursor`. Bump VERSION as a minor, 0.5.1 to 0.6.0.
  Done when `make -C http/httppagination test` passes and lint accepts the README.
- [x] 2.11 `http/httprouter`: the tests, then `pagination`'s `Offset`, `Simple` and `Cursor` onto `Pages`, `install`,
  `corsConfig` and `csrfConfig`. `Pages`' godoc no longer says to pass it to every call. Panic messages keep their text. Done
  when `make -C http/httprouter test` passes.
- [x] 2.12 `http/httprouter/README.md`: the three rows, the Pages row and the three examples. Bump VERSION as a minor, 0.19.0 to
  0.20.0. Done when `make -C http/httprouter lint` accepts the README.
- [x] 2.13 `queue`: the tests, then `MarshalFrame`, `decide`, `retry`, `backoff`, `cloneMessage` and `checkEntries`, and the
  README's rows and its note on writing a backend. Done when `make -C queue test` passes and lint accepts the README.
- [x] 2.14 `queue/framepb`: name `queue.Message.MarshalFrame` in the package's godoc and in `frame.proto`'s comment, then
  `make -C queue generate`. Done when `make check-generated` passes and the generated file changed in that comment alone.
- [x] 2.15 Bump `queue`'s VERSION as a minor, 0.4.4 to 0.5.0.
- [x] 2.16 Verify `cache`, `crypt`, `llm/llmclient`, `http/httpauth`, `http/httppagination`, `http/httprouter` and `queue`.

## 3. The commands

- [x] 3.1 `cmd/pkg`: `ReadReadme`, and `internal/readme`'s twelve functions and `isMembersTable`. Done when
  `make -C cmd/pkg test` passes and `make check-readmes` reports what it does on `origin/main`.
- [x] 3.2 Bump `cmd/pkg`'s VERSION as a patch, 0.1.15 to 0.1.16.
- [x] 3.3 `tools/release`: the eleven functions in `check`, `licence`, `plan`, `publish` and `vulncheck`. Done when
  `make -C tools/release test` passes with gorelease installed, so its comparisons run.
- [x] 3.4 Verify `cmd/pkg` and `tools/release`.

## 4. Modules whose internals change

Each task is done when the module's tests pass, no exported symbol changed (`go doc -all` reads as on `origin/main`), and
VERSION is bumped as a patch to the one given.

- [x] 4.1 `amqp/amqpclient`: `checkConfig`, `connectionSettings`. 0.4.1.
- [x] 4.2 `amqp/amqpqueue`: `validate`. 0.3.6.
- [x] 4.3 `broadcast`: `frame`. 0.5.6.
- [x] 4.4 `cli`: `resolveBuildInfo`, and the test export of it as a method expression. 0.6.2.
- [x] 4.5 `config/configvalidator`: `prefix`, `comparePaths`. 0.4.3.
- [x] 4.6 `http/httpbroadcast`: `problems`, `validate`. 0.4.3.
- [x] 4.7 `http/httpclient`: `transport`, `withProxy`. 0.6.1.
- [x] 4.8 `http/httphealth`: `config`. 0.4.2.
- [x] 4.9 `http/httpopenapi`: `applyRules`, `applyRule`. 0.4.2.
- [x] 4.10 `http/httpvalidation`: `compareSegments`. 0.5.4.
- [x] 4.11 `migrate`: `upResult`, `confirm`, `createTable`, `failed`, `logUpToDate`. 0.1.2.
- [x] 4.12 `mysql/mysqlclient`: `checkConfig`, `driverConfig`. 0.4.1.
- [x] 4.13 `postgres/postgresclient`: `checkConfig`, `poolConfig`. 0.4.1.
- [x] 4.14 `redis/redisbroadcast`: `validate`. 0.3.2.
- [x] 4.15 `redis/redisclient`: `checkConfig`, `uninstall`, `universalOptions`, `credentials`. 0.4.1.
- [x] 4.16 `redis/redislock`: `validate`. 0.3.1.
- [x] 4.17 `schedule`: `apply`, `lateRunLock`, `stopped`, `entryLevel`. 0.1.3.
- [x] 4.18 `ssh/sshclient`: `readKey`. 0.1.3.
- [x] 4.19 `telemetry`: `uninstall`. 0.11.1.
- [x] 4.20 `testing/dialertest`: `guardedCall`. 0.1.1.
- [x] 4.21 `testing/llmclienttest`: `openAIUsageOf`, `writeAnthropicStart`, `writeData`, `writeEvent`. 0.1.2.
- [x] 4.22 Verify each of the 21.

## 5. Verification of the first pull request

- [x] 5.1 Parse every module's non-test, hand-written code for package functions taking a value of a concrete type their package
  declares, and read the list against design decision 1. Done when everything on it fits an exception, but for
  `redis/rediscache`'s `validate` and `http/httpratelimit`'s `setHeaders`, which group 6 moves.
- [x] 5.2 Compare each moved body with `origin/main`'s. Done when the only differences are the receiver's name, calls that
  moved, and the `&c` of the data clients' `check`.
- [x] 5.3 `make sweep` from the root. It's expected to fail in `cache/tieredcache`, `redis/rediscache`, `testing/cachetest` and
  `http/httpratelimit` alone, each naming a function `cache` lost. If it fails anywhere else, fix it and repeat the module's
  Verify.
- [x] 5.4 `make check-generated` and `make check-readmes` pass, and `openspec validate use-generic-methods --strict` does.

## 6. The modules that call cache

These wait for `cache` 0.8.0. Check its tag before asking the module proxy for it.

- [ ] 6.1 `testing/cachetest`: require `cache` 0.8.0 and call the methods in the tests. Bump VERSION as a minor, 0.6.0 to 0.7.0.
  Done when `make -C testing/cachetest test` passes.
- [ ] 6.2 `cache/tieredcache`: the same. Bump VERSION as a minor, 0.1.0 to 0.2.0. Done when `make -C cache/tieredcache test`
  passes.
- [ ] 6.3 `redis/rediscache`: the same, and move `validate`. Bump VERSION as a minor, 0.4.1 to 0.5.0. Done when
  `make -C redis/rediscache test` passes with Docker running, so its Redis tests run.
- [ ] 6.4 `http/httpratelimit`: the same, with the limiter calling `Cache.Update`, and move `setHeaders`. Its README gets an
  "Upgrading to 0.4.0" paragraph: upgrade `cache` with it, and why. Bump VERSION as a minor, 0.3.1 to 0.4.0. Done when
  `make -C http/httpratelimit test` passes and lint accepts the README.

## 7. Verification of the second pull request

- [ ] 7.1 Verify `testing/cachetest`, `cache/tieredcache`, `redis/rediscache` and `http/httpratelimit`.
- [ ] 7.2 Run 5.1's parse again. Done when everything on it fits an exception.
- [ ] 7.3 `make sweep` from the root. If it fails, fix it and repeat 7.1 and 7.3 until it passes.

## Workflow follow-up

- The first pull request opens with groups 6 and 7 open, so the change is archived on the second's branch, after recording in
  `design.md` what happened.
- Run the release tool's `plan` and `check` against `origin/main` before pushing each.
