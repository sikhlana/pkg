## 1. Dependency

- [x] 1.1 Add `github.com/shirou/gopsutil/v4` at its latest release to `tools/release/go.mod` (from `tools/release`, with `GOWORK=off`); verify `GOWORK=off go mod tidy` leaves only gopsutil and its own requirements as additions and `GOWORK=off go build ./...` passes

## 2. Memory cap in the gorelease runner

- [x] 2.1 Move `ErrTimeout` into a new `tools/release/gorelease/errors.go` and add `ErrMemoryLimit` there; add `DefaultMemoryLimit` (2 GiB) and `Runner.MemoryLimit` (bytes, zero meaning the default); verify with `go doc` that the new exports carry godoc
- [x] 2.2 Add the watchdog in `tools/release/gorelease/memory.go` and switch `Run` to `cmd.Start`/`cmd.Wait`: poll gorelease's resident memory with gopsutil every 100 ms and, past the cap, cancel with a cause wrapping `ErrMemoryLimit` (`context.WithCancelCause`); `Run` uses `context.Cause` to return the memory error (naming the cap, the directory, the base, the cycle-of-generic-methods cause and its remedy, and the output so far), the timeout error, or a parent cancellation's own error; a failed memory read stops polling without failing the run; verify the tests in 2.4
- [x] 2.3 Extend `ErrTimeout`'s wrap in `Run` to name its two known causes (a stalled base download, or the apidiff recursion growing slowly); verify `TestRunTimesOut` still passes and asserts the new wording
- [x] 2.4 Add tests in `gorelease_test.go` with the test binary as a stand-in gorelease: a `TestMain` that checks an environment variable before `m.Run` (the child gets gorelease's `-base=...` argument, which flag parsing would reject) and then allocates steadily, printing as it goes; tests for a small `MemoryLimit` returning `ErrMemoryLimit` within a few seconds with the cap and cause in the message, for allocation below the cap returning a normal result, and for a cancelled parent context returning that cancellation, not `ErrMemoryLimit`; verify they run with `GOWORK=off go test -run 'Memory|Cancel' -v ./gorelease/`

## 3. Check wiring and reporting

- [x] 3.1 Add `--gorelease-memory-mib` (default 2048) to `check` in `tools/release/check.go` as a positive-integer `pflag.Value` built like `jobsValue` in `flags.go`, with an `errGoreleaseMemory` sentinel in `tools/release/errors.go`, and pass it into the `gorelease.Runner` for both a prebuilt `--gorelease` binary and a built one; verify a test that `0` and `-1` fail as the flag is parsed, before any module is checked, and that `--help` shows the default
- [x] 3.2 In `tools/release/check/check.go`'s `apiMinimum`, turn a `Run` error wrapping `gorelease.ErrMemoryLimit` or `gorelease.ErrTimeout` into a failing `report.Problem` on the module's `go.mod`, the message naming the bound and the detail carrying gorelease's output; any other `Run` error stays an error; verify with the subtest in 3.3
- [x] 3.3 Add a subtest to `TestAPIMinimum` in `tools/release/check/check_test.go` (skipped under `-short` with it), building a two-module fixture with `fixture.AddModule` the way `released(...)` does and using the pinned gorelease: a pull request changing `logger`, which has a generic method returning its own type instantiated with the method's type parameter in both its tagged release and the branch (apidiff only pairs methods present on both sides), and `kernel`, released and passing, with the runner's `MemoryLimit` at 256 MiB; it expects the report to show `kernel` passing and `logger` failing with a problem naming the cap and cycles of generic methods, and `Report.Failed`; verify it passes with `GOWORK=off go test -run TestAPIMinimum -v ./check/` and finishes in seconds

## 4. Docs

- [x] 4.1 Update `tools/release/README.md`'s check section: the memory cap, `--gorelease-memory-mib` and its default, a bound hit failing the module in the summary with its cause and remedy, and that a module with a cycle of generic methods can't pass until apidiff is fixed; verify the section matches the flag's real name and default
- [x] 4.2 Add to `docs/release.md` why the API comparison is bounded in memory and not only time, citing the apidiff recursion; verify the README links to it where it mentions the cap

## 5. Verification

- [x] 5.1 From `tools/release`, run `GOWORK=off modernize -fix ./...`, `GOWORK=off golangci-lint run --fix ./...` (re-run without `--fix` if it changed files), the full `GOWORK=off go test ./...` and `GOWORK=off go tool govulncheck ./...`; verify every step passes with no new warnings
- [x] 5.2 Run `go test -short ./...` across every module in `go.work`; verify all pass

## 6. Review fixes (round 1)

- [x] 6.1 Drop the directory and output from `Run`'s memory and timeout errors, build `apiMinimum`'s problem message from the module's directory and that error with the output as the detail, without `errors.Unwrap`, and update `Run`'s godoc; verify the check subtest asserts no absolute path in the message
- [x] 6.2 Add a `TestAPIMinimum` subtest with a shell-script gorelease that sleeps for `logger` under a 1s `Timeout`; verify a `go.mod` problem naming the time limit for `logger` while `kernel` is still reported
- [x] 6.3 Add a unit test that `goreleaseRunner` sets `MemoryLimit` to the flag's MiB shifted to bytes; verify it passes
- [x] 6.4 Keep `watchMemory` polling after a failed read until its context ends, update its godoc, and record the change to Decision 2 in design.md's review fixes; verify the gorelease tests pass
- [x] 6.5 Put `apiMinimum`'s `if err != nil` directly under the `Run` call, with the bound branch inside it; verify lint passes
