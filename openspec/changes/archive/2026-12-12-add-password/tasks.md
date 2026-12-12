# Tasks

One tier (design Migration Plan). `password` is new and starts at 0.1.0.

## 1. Scaffolding

- [x] 1.1 Create `password/` with a `go.mod` for `go.saifmahmud.name/pkg/password` (go directive from `.go-version`,
  requiring golang.org/x/crypto at its latest release, config/configvalidator, fx and testify), a `VERSION` of 0.1.0,
  a `Makefile` including `make/module.mk`, and run `make gowork`. Done when `go build ./...` passes and `go.work`
  lists the module.

## 2. Config

- [x] 2.1 `config.go`, `errors.go`: `Config` with `memory_bytes`, `iterations`, `parallelism`, `max_concurrent` and
  their validate tags, the `Default*` constants and unexported resolvers (concurrency from `runtime.GOMAXPROCS(0)`);
  `ErrInvalidHash`, `ErrTooLong` (design Decision 3). Test "The operator tunes the cost" (defaults, too little memory,
  memory above 1 GiB, iterations above 16, too many lanes, a negative `max_concurrent`, each reported under its key).
  Done when the tests run and pass.

## 3. Hashing and verifying

- [x] 3.1 `phc.go`: the strict PHC encoder and decoder (`strings.Cut`, `strconv.ParseUint`, unpadded strict base64
  refusing padding, CR and LF, fields in fixed order) and the bounds check of every decoded field (Decisions 1 and 2).
  Test round trips, a known-answer PHC string from the reference implementation (phc-winner-argon2), and malformed
  input: a bcrypt string, `argon2i`,
  another version, missing or extra fields, padding, CR or LF, `t=0`, `p=0`, `t=17`, memory over 1 GiB, memory under
  8 KiB per lane, a 7-byte salt, a 4-byte or empty key, a 65-byte key, each failing with `ErrInvalidHash`. Done when
  they run and pass.
- [x] 3.2 `password.go`: `Hasher`, `Params`, `New`, `Result`, `Hash` and `Verify` over x/crypto's argon2id, the bounds
  check before taking a slot, constant-time comparison, `NeedsRehash` only on a match, the concurrency cap released with
  `defer`, and the input limit (Decisions 2, 4, 5 and 6). Test "Passwords are hashed with argon2id", "Verifying reports
  whether a password matches" (including a hash under older parameters), "A stored hash is checked before it's used",
  "A hash under other parameters needs rehashing" (including a non-match never needing it), "Concurrent hashes are
  capped" (a burst never exceeding the cap, a cancelled waiter, under the race detector) and "Overlong passwords are
  refused" for both calls, with small parameters so the suite stays fast. Done when they run and pass.

## 4. Module and docs

- [x] 4.1 `module.go`: `Module` providing `*Hasher`. Test under `fxtest.New` with a supplied `Config`. Done when it
  runs and passes.
- [x] 4.2 `password/README.md` (Configuration with YAML and sizing memory with `max_concurrent`, Exported Members,
  Usage with Standalone and With fx: sign-up hashing, sign-in verifying and rehashing on `NeedsRehash`, verifying
  against a dummy hash made with `Hash` at startup for an unknown user so timing doesn't reveal accounts, and test
  parameters inside the bounds, 64 KiB, 1 iteration and 1 lane, naming the floor of 8 KiB per lane) and the
  root README Modules row. Done when every exported symbol has a row and the tables have even columns.
- [x] 4.3 Verification on `password`: `make fix`, `make lint`, `make test` (race), `make vulncheck`. Done when all four
  pass.
- [x] 4.4 `make sweep` across every module. If it fails, fix and repeat 4.3 and 4.4 until it passes.

## 5. Review fixes

- [x] 5.1 Round 1 findings 1-6 (design.md Review fixes): context checked on both sides of the slot select, leading
  zeros refused, a 64-byte salt ceiling and a 512-byte string cap, a salt that isn't 16 bytes needing rehashing, the
  cap test asserting a peak of exactly 2, and doc links; each with its test, the README, spec delta and design
  updated. Then repeat 4.3 and 4.4. Done when the new tests run and pass and both verification steps pass.
- [x] 5.2 Round 2 findings 1-4 (design.md Review fixes): the README's sign-in example answering known and unknown
  users alike, memory sizing by the largest stored hash, the cancelled-waiter test blocked in acquire through
  testing/synctest, and the strict base64 encoding built in decode. Then repeat 4.3 and 4.4. Done when the waiter
  test fails without the select's context case and passes with it, and both verification steps pass.
- [x] 5.3 Round 3 nits 1-4 and the kept GOMAXPROCS default (design.md Review fixes): the sign-in example verifying
  the dummy on a corrupt hash, the Standalone example validating its Config and the godoc saying it must pass its
  tags, the proposal's salt and string caps, artifact lines rewrapped to 120, and the default cap's CPU scaling in
  Decision 3, Risks and the README. Then repeat 4.3 and 4.4. Done when both pass and validate --strict passes.

## Workflow follow-up

- Archive the change on its branch, recording deviations and review fixes in design.md and writing
  `docs/password.md` from the flagged rationale, linked from the root README.
