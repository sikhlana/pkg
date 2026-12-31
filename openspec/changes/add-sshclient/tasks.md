# Tasks

One pull request (design.md, Migration Plan). Tests are written first, and each runs and fails before the code it covers.
"The scenarios of X" means the requirement of that name in specs/sshclient/spec.md, each as a test.

## 1. Groundwork

- [ ] 1.1 Confirm design.md's Context against the pinned versions of goph, x/crypto, skeema/knownhosts and shellescape,
  and record any difference in design.md under "Decided during implementation". Done when each claim has been checked in
  the module cache source
- [ ] 1.2 Create `ssh/sshclient` at 0.1.0: go.mod, Makefile, VERSION, a README from `go run ./cmd/pkg readme new`,
  `sshclient.go` with the package doc, and `errors.go`. Run `make gowork` to register it. Done when
  `make -C ssh/sshclient lint` runs
- [ ] 1.3 Write the in-process test server in `helpers_test.go`: x/crypto on 127.0.0.1:0, with chosen host keys and
  certificates, accepted user keys, scripted commands, forwarded connections, a recorded list of connections and
  authentication attempts, and switches to stall the handshake, to refuse sessions, to refuse or never answer a command,
  to drop the connection at a chosen step, to hold back keepalive answers, and to stop answering at all. Beside it, an
  agent on a Unix socket that can stop answering at listing or at signing. Done when a plain x/crypto client connects
  through both and runs a command

## 2. Config and settings

- [ ] 2.1 `config.go` and `spec.go`: `Config` and its `Validate`, `Settings`, `Spec`, the `Default*` constants and
  resolvers, as design.md Decision 2 describes. Test the scenarios of "Config validation" and "Turning host key checks
  off is explicit" that validation decides, each sentinel and key, an IPv6 address in brackets, and the section loaded
  through configloader with `key` as a `file:` URI. Done when they pass

## 3. Connecting

- [ ] 3.1 `hostkey.go`: the callback and algorithms from the known hosts file, as design.md Decision 5 describes. Test
  the scenarios of "Host keys are checked", "Host key failures are told apart" and "Any one listed key type is enough",
  authorities and host keys of each pair of types, a file that can't be read and one with no valid line, a connection
  whose remote address isn't a host and port, and `ErrNoHostKeyAlgorithm`. Done when they pass
- [ ] 3.2 `auth.go`: the signers of the key and the agent as one method, as design.md Decision 4 describes. Test the
  scenarios of "The key and the agent are both offered" and "Credentials stay out of errors and records", each of the
  four key sentinels, an agent that never lists its keys, and that the agent's connection is closed after connecting and
  after a failure. Done when they pass
- [ ] 3.3 `provider.go` and `module.go`: `Provider`, `ProviderParams`, `NewProvider`, `WithName`, `WithDialContext` and
  `Module`, as design.md Decisions 1, 3 and 6 describe. Test the scenarios of "Rotated files are picked up by the next
  connection", "Addresses are tried in turn", "Connecting is bounded", "Timeouts are developer settings", "The caller can
  supply the way to the server", "Records go to the app's logger" and the logged warning of "Turning host key checks off
  is explicit"; `Module` under fxtest with and without a logger; the timeout and the context each ending an attempt
  through a first client whose server has stopped answering; an agent that stalls signing for the first address and
  answers a second connection, and one that then answers nothing, whose error keeps the first address's failure; and
  that no attempt leaves a connection or goroutine behind. Done when they pass

## 4. The client

- [ ] 4.1 `client.go`: `Client` with `DialContext`, `Goph`, `Wait` and `Close`, and the keepalive, as design.md
  Decisions 7 and 9 describe. Test the scenarios of "A dead connection is noticed", "The end of a connection is told
  plainly", "A connection never reconnects" and "Connections open through the server", a client lost through another whose
  server has gone, a connection the server refuses while it's up, and that the keepalive ends with the client. Those that
  run a command wait for 4.2. Done when they pass
- [ ] 4.2 `run.go`: `Run` with `WithStdin`, `WithStdout` and `WithStderr`, as design.md Decision 8 describes. Test the
  scenarios of "Command arguments are quoted", "A command's input and output are the caller's", "A failing writer ends
  the command", "A failed command says why", "A refused command is told apart", "A command ends with its context" and "A
  client is safe for concurrent use", those 4.1 left, a context that ends while the session opens and one that ends while
  the connection can't take a message, a write racing the return under `-race`, and a refused command whose context ends
  while the server holds back its keepalive answer, after which another command runs on the same client once the server
  answers again. Done when they pass

## 5. A real server and docs

- [ ] 5.1 Add an integration test against OpenSSH in a container pinned by version, skipped under `-short`: arguments
  with quotes, spaces, newlines and `$()`, a cancelled `sleep` that's gone from the server's process list, a cancelled
  program that ignores SIGTERM with another command run after it, a server whose known hosts entry is one of three key
  types, a host certificate whose authority has another type of key, a user with `MaxSessions 0`, a connection through
  one client to a second server, and goph's upload and download. Done when it passes with Docker running and skips with
  `-short`
- [ ] 5.2 Write `ssh/sshclient/README.md`: every key with its rule, listing many hosts with `@cert-authority` before
  mentioning `insecure_ignore_host_key`, mapping `SSH_AUTH_SOCK`, the exports, and usage standalone and with fx, a host
  behind a bastion, SFTP through `Goph` with goph's limits, logging output through `log.NewWriter`, telling the host key
  failures apart, and the limits design.md names: POSIX shells, programs that ignore SIGTERM and the sessions they hold,
  forced commands, blocked readers and writers, connections without deadlines, and known hosts lines that are skipped,
  `@revoked` ones included. Done when `make -C ssh/sshclient lint` accepts it and its Go snippets compile as example
  tests
- [ ] 5.3 Add the root README row, alphabetically, and run `make gowork` again so `cmd/pkg` carries the overview. Bump
  `cmd/pkg/VERSION` from 0.1.6 to 0.1.7 (patch: generated values). Done when `make check-generated` and
  `make check-readmes` pass

## 6. Verification

- [ ] 6.1 On `ssh/sshclient`, with Docker running, and on `cmd/pkg`: `make fix`, `make lint`, `make test` and
  `make vulncheck`. Done when every step passes on both
- [ ] 6.2 Run `make sweep`. If it fails, fix, and repeat 6.1 and the sweep until it passes
