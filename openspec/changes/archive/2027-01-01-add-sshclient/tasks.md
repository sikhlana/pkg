# Tasks

One pull request (design.md, Migration Plan). Tests are written first, and each runs and fails before the code it covers.
"The scenarios of X" means the requirement of that name in specs/sshclient/spec.md, each as a test.

## 1. Groundwork

- [x] 1.1 Confirm design.md's Context against the pinned versions of goph, x/crypto, skeema/knownhosts and shellescape,
  and record any difference in design.md under "Decided during implementation". Done when each claim has been checked in
  the module cache source
- [x] 1.2 Create `ssh/sshclient` at 0.1.0: go.mod, Makefile, VERSION, a README from `go run ./cmd/pkg readme new`,
  `sshclient.go` with the package doc, and `errors.go`. Run `make gowork` to register it. Done when
  `make -C ssh/sshclient lint` runs
- [x] 1.3 Write the in-process test server in `helpers_test.go`: x/crypto on 127.0.0.1:0, with chosen host keys and
  certificates, accepted user keys, scripted commands, forwarded connections, a recorded list of connections and
  authentication attempts, and switches to stall the handshake, to refuse sessions, to refuse or never answer a command,
  to drop the connection at a chosen step, to hold back keepalive answers, and to stop answering at all. Beside it, an
  agent on a Unix socket that can stop answering at listing or at signing. Done when a plain x/crypto client connects
  through both and runs a command

## 2. Config and settings

- [x] 2.1 `config.go` and `spec.go`: `Config` and its `Validate`, `Settings`, `Spec`, the `Default*` constants and
  resolvers, as design.md Decision 2 describes. Test the scenarios of "Config validation" and "Turning host key checks
  off is explicit" that validation decides, each sentinel and key, an IPv6 address in brackets, and the section loaded
  through configloader with `key` as a `file:` URI. Done when they pass

## 3. Connecting

- [x] 3.1 `hostkey.go`: the callback and algorithms from the known hosts file, as design.md Decision 5 describes. Test
  the scenarios of "Host keys are checked", "Host key failures are told apart" and "Any one listed key type is enough",
  authorities and host keys of each pair of types, a file that can't be read and one with no valid line, a connection
  whose remote address isn't a host and port, and `ErrNoHostKeyAlgorithm`. Done when they pass
- [x] 3.2 `auth.go`: the signers of the key and the agent as one method, as design.md Decision 4 describes. Test the
  scenarios of "The key and the agent are both offered" and "Credentials stay out of errors and records", each of the
  four key sentinels, an agent that never lists its keys, and that the agent's connection is closed after connecting and
  after a failure. Done when they pass
- [x] 3.3 `provider.go` and `module.go`: `Provider`, `ProviderParams`, `NewProvider`, `WithName`, `WithDialContext` and
  `Module`, as design.md Decisions 1, 3 and 6 describe. Test the scenarios of "Rotated files are picked up by the next
  connection", "Addresses are tried in turn", "Connecting is bounded", "Timeouts are developer settings", "The caller can
  supply the way to the server", "Records go to the app's logger" and the logged warning of "Turning host key checks off
  is explicit"; `Module` under fxtest with and without a logger; the timeout and the context each ending an attempt
  through a first client whose server has stopped answering; an agent that stalls signing for the first address and
  answers a second connection, and one that then answers nothing, whose error keeps the first address's failure; and
  that no attempt leaves a connection or goroutine behind. Done when they pass

## 4. The client

- [x] 4.1 `client.go`: `Client` with `DialContext`, `Goph`, `Wait` and `Close`, and the keepalive, as design.md
  Decisions 7 and 9 describe. Test the scenarios of "A dead connection is noticed", "The end of a connection is told
  plainly", "A connection never reconnects" and "Connections open through the server", a client lost through another whose
  server has gone, a connection the server refuses while it's up, and that the keepalive ends with the client. Those that
  run a command wait for 4.2. Done when they pass
- [x] 4.2 `run.go`: `Run` with `WithStdin`, `WithStdout` and `WithStderr`, as design.md Decision 8 describes. Test the
  scenarios of "Command arguments are quoted", "A command's input and output are the caller's", "A failing writer ends
  the command", "A failed command says why", "A refused command is told apart", "A command ends with its context" and "A
  client is safe for concurrent use", those 4.1 left, a context that ends while the session opens and one that ends while
  the connection can't take a message, a write racing the return under `-race`, and a refused command whose context ends
  while the server holds back its keepalive answer, after which another command runs on the same client once the server
  answers again. Done when they pass

## 5. A real server and docs

- [x] 5.1 Add an integration test against OpenSSH in a container pinned by version, skipped under `-short`: arguments
  with quotes, spaces, newlines and `$()`, a cancelled `sleep` that's gone from the server's process list, a cancelled
  program that ignores SIGTERM with another command run after it, a server whose known hosts entry is one of three key
  types, a host certificate whose authority has another type of key, a user with `MaxSessions 0`, a connection through
  one client to a second server, and goph's upload and download. Done when it passes with Docker running and skips with
  `-short`
- [x] 5.2 Write `ssh/sshclient/README.md`: every key with its rule, listing many hosts with `@cert-authority` before
  mentioning `insecure_ignore_host_key`, mapping `SSH_AUTH_SOCK`, the exports, and usage standalone and with fx, a host
  behind a bastion, SFTP through `Goph` with goph's limits, logging output through `log.NewWriter`, telling the host key
  failures apart, and the limits design.md names: POSIX shells, programs that ignore SIGTERM and the sessions they hold,
  forced commands, blocked readers and writers, connections without deadlines, and known hosts lines that are skipped,
  `@revoked` ones included. Done when `make -C ssh/sshclient lint` accepts it and its Go snippets compile as example
  tests
- [x] 5.3 Add the root README row, alphabetically, and run `make gowork` again so `cmd/pkg` carries the overview. Bump
  `cmd/pkg/VERSION` from 0.1.6 to 0.1.7 (patch: generated values). Done when `make check-generated` and
  `make check-readmes` pass

## 6. Verification

- [x] 6.1 On `ssh/sshclient`, with Docker running, and on `cmd/pkg`: `make fix`, `make lint`, `make test` and
  `make vulncheck`. Done when every step passes on both
- [x] 6.2 Run `make sweep`. If it fails, fix, and repeat 6.1 and the sweep until it passes

## 7. Review round 1

Each fix has a test that failed before it. design.md, "Review fixes", says what changed and why.

- [x] 7.1 `client.go` and `run.go`: `Close` waits, within a bound, until the server has handled the signal of every command
  running or being stopped, whatever the connection does (findings 1 and 6), and the README's limits say that and that a
  command cancelled in its first milliseconds on a busy server can run on. Done when the tests pass, with no program left
  running against OpenSSH
- [x] 7.2 `run.go`: a command whose output the caller takes succeeds or fails on its own only once the connection is known to
  be up (finding 2), with the checks shared. Done when the tests pass
- [x] 7.3 `hostkey.go`: a listed key is accepted though its certificate isn't (finding 3), and the README says that an IPv6
  address on another port needs its own line (finding 7). Done when the tests pass
- [x] 7.4 `run.go` and `errors.go`: `ErrInvalidCommand` for a NUL byte and for a line that's too long, with the longest line
  OpenSSH takes measured, and the requirement added to the spec (findings 4 and 5). Done when the tests pass
- [x] 7.5 `auth.go`: the keys are offered one at a time, so one that can't sign doesn't stop the next (finding 8). Done when
  the tests pass
- [x] 7.6 `client.go`: each keepalive has a whole interval from when it's sent (finding 9). Done when the tests pass
- [x] 7.7 Repeat 6.1 and 6.2 on the final code. Done when every step passes

## 8. Review round 2

As in section 7.

- [x] 8.1 `run.go`: every argument is quoted, the program included (finding 1). Done when the tests pass and the README's error
  examples still read as shown
- [x] 8.2 `run.go`: a writer that fails once the context or the client has ended doesn't hide that (finding 2). Done when the
  tests pass
- [x] 8.3 `provider.go`: a failure inside a `WithDialContext` function isn't taken for this connection's own (finding 3). Done
  when the tests pass
- [x] 8.4 Narrow "Any one listed key type is enough" in the spec, with its scenario as a test, and say it in the README. Done
  when `openspec validate add-sshclient --strict` and the test pass
- [x] 8.5 Repeat 6.1 and 6.2 on the final code. Done when every step passes

## 9. Review round 3

As in section 7.

- [x] 9.1 `tunnel.go`: reads and writes on a connection from `DialContext` say when the client ended them (finding 1), with the
  requirement added to the spec, and godoc and README to match. Done when the tests pass
- [x] 9.2 `client.go`, `run.go` and `hostkey.go`: what an error is about is decided by whose it is, not by what its chain holds
  (finding 1c). Done when an inner client is lost, not closed, once the outer one is closed, and the tests pass
- [x] 9.3 `auth.go`: an encrypted key with a passphrase that doesn't open it fails with `ErrWrongPassphrase`, an empty one
  included (finding 2). Done when the tests pass
- [x] 9.4 README: a key on a line that also has a pattern (finding 3), and forced commands that parse their line (finding 4).
  Done when `make -C ssh/sshclient lint` accepts it
- [x] 9.5 Repeat 6.1 and 6.2 on the final code. Done when every step passes

## 10. Review round 4

As in section 7.

- [x] 10.1 `tunnel.go`: writes at once take turns (finding 1), and `CloseWrite` and `Close` return what a `net.TCPConn`'s
  callers expect, or what ended the client (finding 2). Done when the tests pass
- [x] 10.2 `run.go`: a writer that blocks doesn't hold up the other stream's, unless both are the same writer (finding 3).
  Done when the tests pass, `TestOneBufferForBothStreams` included
- [x] 10.3 `client.go`: an address that can't be sent fails alone with `ErrInvalidAddress` (finding 4), with the requirement
  added to the spec, and godoc and README to match. Done when the tests pass, and everything else a caller can hand over
  has been tried against OpenSSH
- [x] 10.4 Repeat 6.1 and 6.2 on the final code. Done when every step passes

## 11. Review round 5

As in section 7.

- [x] 11.1 `client.go`: a context that has ended is reported before the client's end (finding 1), with godoc and README to
  match. Done when the tests pass
- [x] 11.2 `run.go`: a reader's failure is reported whatever the program's status (finding 2), with godoc and README saying
  what the program sees, and input cut short by a lost connection fails with `ErrConnectionLost` (finding 5). Done when the
  tests pass, `TestOnlyACommandWithOutputCostsACheck` included
- [x] 11.3 `tunnel.go`: writes and `CloseWrite` fail with `syscall.EPIPE` once the other side has closed the connection
  (finding 3), with godoc and README to match. Done when the tests pass
- [x] 11.4 `auth.go`: `ErrWrongPassphrase` only when the passphrase is at fault, and `ErrInvalidKey` says that the key's type or
  encryption may not be supported (finding 4), with godoc and README to match. Done when the tests pass
- [x] 11.5 Spec: turns are promised only for a writer whose type can be compared (finding 6). Done when
  `openspec validate add-sshclient --strict` passes
- [x] 11.6 `tunnel.go` and `client.go`: something the caller or the end of the client stopped is never put down to the other
  side, found by the load runs. Done when it doesn't happen with the window widened, and seventy loaded runs pass
- [x] 11.7 Repeat 6.1 and 6.2 on the final code. Done when every step passes

## 12. Review round 6

As in section 7.

- [x] 12.1 `run.go`: no read of the caller's reader begins once `Run` has returned, and the program isn't told its input has
  ended before it's been asked to stop (finding 1), with godoc and README to match. Done when the tests pass, and against
  OpenSSH no cancelled upload is kept as whole
- [x] 12.2 `tunnel.go`: `Close` and a write that's blocked return at once, whatever the link is doing (finding 2), with godoc
  and README to match. Done when the tests pass and nothing is left once the client ends
- [x] 12.3 `go.mod`: github.com/pkg/sftp v1.13.13. Done when `make -C ssh/sshclient vulncheck` lists nothing
- [x] 12.4 Spec: the end of a connection yields to a context that has ended; design.md: the frozen process is a known risk.
  Done when `openspec validate add-sshclient --strict` passes
- [x] 12.5 Repeat 6.1 and 6.2 on the final code. Done when every step passes

## 13. Review round 7

As in section 7.

- [x] 13.1 `client.go`: nothing that says the client was lost matches `io.EOF` (finding 1). Done when the tests pass, for a client
  that runs through another too
- [x] 13.2 `tunnel.go`: writes and `CloseWrite` end with the client (finding 2), with godoc and README saying when a waiting read
  does. Done when the tests pass
- [x] 13.3 Godoc, README, design.md and spec: the longest line is OpenSSH's (finding 3), no read of the caller's reader begins
  after running returns, how to close a client after a tunnelled write, and ending a waiting read is the dialer's. Done
  when `openspec validate add-sshclient --strict` and `make -C ssh/sshclient lint` pass
- [x] 13.4 Repeat 6.1 and 6.2 on the final code. Done when every step passes

## 14. Review round 8

As in section 7.

- [x] 14.1 `tunnel.go`: every read that's waiting ends with the connection (finding 1). Done when the tests pass, for each way a
  connection ends
- [x] 14.2 `hostkey.go`: why a certificate is refused doesn't depend on other lines of the file (finding 2). Done when the tests
  pass
- [x] 14.3 `run.go` and `client.go`: the widest comments are wrapped (finding 3). Done when `make -C ssh/sshclient lint` passes
- [x] 14.4 Repeat 6.1 and 6.2 on the final code. Done when every step passes

## 15. Review round 9

As in section 7.

- [x] 15.1 A read of the caller's reader that was let through just before `Run` returned can still begin after it (finding 1).
  A flag under a lock doesn't stop it, and only waiting for that read does, so the spec allows it. Done when the spec, the
  godoc, the README and design.md say the same
- [x] 15.2 design.md: a known hosts file replaced while it's read is a known risk (finding 2). Done when
  `openspec validate add-sshclient --strict` passes

## 16. Review round 10

As in section 7.

- [x] 16.1 `auth.go` and `hostkey.go`: the context ends reading the key, its passphrase and the known hosts file at once, and
  opening a slow key (finding 1), with godoc, README and design.md to match. Done when the tests pass
- [x] 16.2 README and design.md: a host certificate has to name the exact host (finding 2). Done when
  `make -C ssh/sshclient lint` passes
- [x] 16.3 Repeat 6.1 and 6.2 on the final code. Done when every step passes

## 17. After the review

As in section 7.

- [x] 17.1 `auth.go`: a key that's both configured and in the agent is offered once. Done when the test passes, and when
  OpenSSH accepts a sixth key behind it
- [x] 17.2 Repeat 6.1 and 6.2 on the final code. Done when every step passes

## 18. A review with a Go checklist

As in section 7.

- [x] 18.1 `run.go`: a writer that returns too high a count has failed (finding 1). Done when the test passes
- [x] 18.2 `provider.go`: a nil function leaves the `net.Dialer` (finding 2), with godoc and README to match. Done when the
  test passes
- [x] 18.3 Repeat 6.1 and 6.2 on the final code. Done when every step passes
