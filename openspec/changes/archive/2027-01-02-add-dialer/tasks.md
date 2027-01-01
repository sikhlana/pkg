# Tasks

Four tiers, one pull request each (design.md, Migration Plan). "Verify" on a module means `make fix`, `make lint`,
`make test` (race, with Docker running) and `make vulncheck` on it, all passing. Tests are written first, and each runs and
fails before the code it covers.

## 1. Tier 1: fx/fxwiring, factories and sections

- [x] 1.1 `factories.go`: `Factories`, `Factory`, `Section`, `FactoriesOf` and `SectionsOf`, as design.md Decision 3 describes.
  Test every scenario of the fxwiring delta under fxtest, the shapes a constructor can wrongly have (nil, variadic, one returning
  the instance itself, a factory with other parameters, and one returning another type), and that a factory's error comes back
  unwrapped. Done when they pass
- [x] 1.2 Check it against cache before it's published: move a copy of cache outside the branch onto it, and run its tests,
  cachetiered's and rediscache's over that. Done when all pass with no test changed, error texts included
- [x] 1.3 `fx/fxwiring/README.md`: a row for each export, how a module uses them with the group tag it collects from, and the
  factories in the overview. Done when `make lint` passes
- [x] 1.4 Bump `fx/fxwiring/VERSION` from 0.1.1 to 0.2.0 (minor: new exports)
- [x] 1.5 Verify `fx/fxwiring`
- [x] 1.6 Run `make gowork`, bump `cmd/pkg/VERSION` from 0.1.7 to 0.1.8 (patch: baked values), and verify `cmd/pkg`. Done when
  `make check-generated` passes
- [x] 1.7 Run `make sweep`. If it fails, fix, and repeat 1.5, 1.6 and the sweep until it passes

## 2. Tier 2: cache onto the factories (waits for fxwiring 0.2.0 to be published)

- [x] 2.1 Raise the fxwiring requirement and replace cache's own registration, section and matching code. Done when its tests
  pass unchanged, and no exported name or error text differs
- [x] 2.2 Bump `cache/VERSION` from 0.6.2 to 0.7.0 (minor: a raised requirement)
- [x] 2.3 Verify `cache`, and run the tests of `cache/cachetiered`, `redis/rediscache` and `testing/cachetest` in workspace mode

## 3. Tier 2: dialer (waits for fxwiring 0.2.0 to be published)

- [x] 3.1 Create the module at 0.1.0: go.mod, Makefile, VERSION, a README from `go run ./cmd/pkg readme new`, and `make gowork`.
  Done when `make -C dialer lint` runs
- [x] 3.2 `backend.go`, `config.go` and `errors.go`: `Backend`, `ProvideBackend`, `Config`, `EntryConfig`, `ProvideConfig` and the
  sentinels, as design.md Decision 2 describes. Test the scenarios of the dialer delta on names, backends, modes and sections,
  through configloader where the config comes from a file, an entry left empty in the file and filled from the environment
  included, and that a section's problems carry their full key. Done when they pass
- [x] 3.3 `dialer.go`: `Dialers`, `Dialer`, `New` and `Params`, as Decisions 4 and 5 describe. Test the rest of the delta's
  scenarios with backends of the test's own: a dial from a constructor, an unused entry, opening before and closing after a
  client's hooks, two slow ones that open at once, one of two that fails to open, a dial after the app has stopped, a nil
  `*Dialers`, asking for one name from many goroutines, building by hand, and a failed dial as a `*net.OpError` that's a timeout
  only when the backend's error was. Done when they pass under `-race`
- [x] 3.4 `native.go`: `ProvideNative`. Run `nettest.TestConn` over its connections, and dial one's remote address again. Done when
  they pass
- [x] 3.5 `module.go`: `Module`, which checks every entry as the app is built, whether or not anything asks for a dialer. Done when
  a mistyped mode fails an app that has no client
- [x] 3.6 `dialer/README.md`: the config as a table and a file, naming dialers after what they reach, that an entry has to be in
  the file before the environment can fill it, several commands over one config file, wiring with native and with a backend of the
  app's own, what the `Backend` contract asks, and use without fx. Done when `make lint` passes and every export has a row
- [x] 3.7 The root README's Modules row, in order, and dialer's placement for `pkg docs`, beside the other modules with backends.
  Done when the row is there and a placement test passes
- [x] 3.8 `openspec/config.yaml`: the exception of design.md Decision 1 after the declared-names rule, and `dialer` beside `codec`
  as a contract module. `docs/config.md`: the same exception with its reason. Done when both say it
- [x] 3.9 Verify `dialer`
- [x] 3.10 Run `make gowork`, bump `cmd/pkg/VERSION` from 0.1.8 to 0.1.9 (patch: baked values and a placement note), and verify
  `cmd/pkg`. Done when `make check-generated` and `make check-readmes` pass
- [x] 3.11 Run `make sweep`. If it fails, fix, and repeat 2.3, 3.9, 3.10 and the sweep until it passes

## 4. Tier 3: testing/dialertest (waits for dialer 0.1.0 to be published)

- [x] 4.1 Create the module at 0.1.0, as 3.1 does. Done when `make -C testing/dialertest lint` runs
- [x] 4.2 `conformance.go`: `Conformance`, as design.md Decision 10 describes. Run it over a native backend, and over one broken
  backend for each case: deadlines ignored, a close that leaves a read waiting and one that leaves a write, a blank address, no
  dialling before opening, one dial at a time, a context ignored, a refused address that breaks the backend, an error from closing
  one never opened, and dialling after closing. Done when the first passes and each of the others fails on the case it breaks,
  within 15s a case, with every backend closed
- [x] 4.3 `testing/dialertest/README.md`, and a `## Test Helpers` section in `dialer/README.md` with a bump of `dialer/VERSION` to
  0.1.1 (patch: docs). Done when `make check-readmes` passes
- [x] 4.4 Verify `testing/dialertest` and `dialer`
- [x] 4.5 Make the suite call a backend only within a limit, its connections' closing included, and fail the slow dial's case when
  that dial isn't waiting. Run it over a dial, a read and a close that never return, a close that waits for a read, a slow dial cut
  short, and a connection that ends with its dial's context. Say in `Backend`'s godoc, both READMEs and `Conformance`'s godoc that a
  connection outlives that context. Done when each fails on the cases it breaks within 15s, and 4.4 passes again
- [x] 4.6 Hold the suite to its limits whatever a backend does: a nil pointer beside an error, a deadline or a remote address that
  never returns, a connection for an ended context, and neither a connection nor an error. Make the address that never answers, and
  the package's own tests, independent of how quick a dial is. Say the limits as they are, 5s a call and 10s a case of nettest's.
  Done when the tests pass five times in five on Linux with a busy loop for each core, and 4.4 passes again
- [x] 4.7 Check that a read and a write whose deadline passes each fail with an error that matches `os.ErrDeadlineExceeded` and
  reports a timeout, in a case of the suite's own. Run it over a backend with a timeout of its own. Say what the error matches in
  `dialer/README.md`, `Backend`'s godoc and the suite's own. Done when that backend fails the new case alone, and 4.4 passes again

## 5. Tier 3: the clients (waits for dialer 0.1.0 to be published)

Each client's tests use a dialer whose backend maps a name that doesn't resolve to the test server's real address and counts its
dials, so a connection that bypasses it fails.

- [x] 5.1 `redis/redisclient`: `Config.Dialer`, `ProviderParams.Dialers`, and the dial function with TLS after it, as design.md
  Decision 9 describes. Test every scenario of its delta against the containers the module uses, a single node, a cluster, Sentinel
  and TLS with a right and a wrong host name, that the process's resolver is never asked for the address, by replacing
  `net.DefaultResolver`'s dial in a test that runs alone, and that a client with no dialer leaves go-redis's own dialling and
  endpoint type alone. Done when they pass
- [x] 5.2 `postgres/postgresclient`: the same, with `LookupFunc`. Test its delta, the cancelled query by looking in
  `pg_stat_activity` for that query's own text, which fails when the backend's connections report `0.0.0.0:0`. Done when they pass
- [x] 5.3 `mysql/mysqlclient`: the same. Test its delta, and that a dialer that never answers fails within the connect timeout. Done
  when they pass
- [x] 5.4 `amqp/amqpclient`: the same, through its own dialer. Test its delta, the reconnect by closing the connection from the
  broker. Done when they pass
- [x] 5.5 `http/httpclient`: the same, within the dial timeout, reported with the spec's other problems. Test its delta against
  in-process servers, HTTP/2 and a proxy behind the dialer included. Done when they pass
- [x] 5.6 Each client's README: the `dialer` row, what it does to host names, and the limits design.md names: the first few
  commands after a loss for Redis, and the keep-alive setting and the proxy for httpclient. `docs/data-clients.md`: a
  paragraph on dialers. Done when `make check-readmes` passes
- [x] 5.7 Bump the VERSIONs: redisclient, postgresclient and mysqlclient to 0.4.0, amqpclient to 0.3.0 and httpclient to
  0.6.0 (minor: new exports and a new requirement)
- [x] 5.8 Verify the five clients
- [x] 5.9 The root README's row for dialertest, `make gowork`, and `cmd/pkg/VERSION` from 0.1.9 to 0.1.10 (patch: baked values).
  Done when `make check-generated` passes and `cmd/pkg` verifies
- [x] 5.10 Run `make sweep`. If it fails, fix, and repeat 4.4, 5.8, 5.9 and the sweep until it passes
- [x] 5.11 `redis/redisclient`: measure how often one command that can't connect dials, direct and through a dialer, for a single
  node, a cluster and Sentinel. Say it in the README, the Provider's godoc and `docs/data-clients.md`, and pin the number for a
  single node in a test. Done when the test passes and the three agree with what was measured
- [x] 5.12 `docs/data-clients.md`, `docs/queue.md` and `redis/redisclient/README.md`: give the reason or the rule where a sentence
  credits a person with a decision. Done when no file outside the archive names one, apart from LICENSE and the module path
- [x] 5.13 `mysql/mysqlclient`: check an idle connection that has no socket before the driver reuses it, as design.md Decision 9
  describes. Test against the container, plain and over TLS, that no query fails after the server closes the idle connections and
  that good ones are kept, and by itself that a connection in use within the second is never read, that no deadline is left behind,
  and that one with a socket is left alone. Say what's left in the README and `docs/data-clients.md`. Done when they pass under
  `-race`, and 5.8 passes again for it
- [x] 5.14 `redis/redisclient`: the same check where there's no TLS, which keeps the start of a push for the next read, shares a
  lock with reads and counts as use. Test against the containers, a single node, a cluster's nodes and a primary behind a Sentinel, that
  no command fails after the server closes more idle connections than go-redis makes attempts, that good ones are kept, and that a
  push to an idle one arrives whole; and by itself what 5.13 names, the push and the lock. Measure closing a client and losing the
  tunnel, and say what each costs in the README and here. Done when they pass under `-race`, the suites of rediscache, redislock
  and redisbroadcast pass in workspace mode, and 5.8 passes again for it
- [x] 5.15 `redis/redisclient`: end a named client's ping a little before the app's start does, and add the last dial that failed to
  its error. Test with a short start timeout that the error names the client and what failed, for a dialer that never answers, a
  cluster behind one, an address that never answers and a server that accepts and never does, and that the client is closed and its
  metrics unregistered. Say that a TLS handshake that isn't answered isn't tried again. Name the app's Dialers among what each
  client's Module takes. Done when they pass, and 5.8 passes again

## 6. Tier 4: ssh/sshdialer (waits for dialer 0.1.1 and dialertest 0.1.0 to be published)

- [x] 6.1 Create the module at 0.1.0, as 3.1 does. Done when `make -C ssh/sshdialer lint` runs
- [x] 6.2 `conn.go`: the wrapper of design.md Decision 7. Test it with `nettest.TestConn` over a tunnel, and by itself: data that
  arrives after a deadline is kept, a write after a timed-out one stays in order and gets its failure, a write on a lost connection
  reports 0 written, a write ended by closing reports what was sent, failures are `*net.OpError`s and a normal end a bare `io.EOF`,
  `CloseWrite` follows what was written, and closing ends a waiting read at once. Done when they pass under `-race`, ten times
  over
- [x] 6.3 `backend.go`: the shared connection of Decision 6. Test every scenario of the sshdialer delta against an in-process server
  built with x/crypto that forwards, stalls, refuses, restarts and counts its clients, and that closing the backend ends an attempt
  under way and leaves no goroutine. Done when they pass under `-race`
- [x] 6.4 `module.go` and `settings.go`: `Module`, `Settings`, `WithSettings` and `AsSettings`. Test under fxtest with the real
  modules, a bad setting included. Done when they pass
- [x] 6.5 Run `dialertest.Conformance` over it, and one integration test against OpenSSH in a container, skipped under `-short`: a
  name only the server resolves, a server restart with a MySQL pool whose idle connection died in it, and a rotated key. Done when
  they pass
- [x] 6.6 `ssh/sshdialer/README.md`: the section, wiring beside `sshclient.Module`, what a lost server looks like, to Redis
  too, and how long it takes to notice, sharing one connection, two entries for two, and waiting for the answer to what has
  to arrive before the app stops. Done when `make lint` passes and every export has a row
- [x] 6.7 Verify `ssh/sshdialer`

## 7. Tier 4: socks5/socks5dialer (waits for dialer 0.1.1 and dialertest 0.1.0 to be published)

- [x] 7.1 Create the module at 0.1.0, as 3.1 does. Done when `make -C socks5/socks5dialer lint` runs
- [x] 7.2 `config.go` and `backend.go`, as design.md Decision 8 describes. Test every scenario of the socks5dialer delta against
  go-socks5, with a name only the proxy resolves, a refused address, a rotated password and a rejected one searched for in the error
  and the log, and that its connections still have a socket the drivers can check. Done when they pass
- [x] 7.3 `module.go`, and `dialertest.Conformance` over the backend. Done when both pass
- [x] 7.4 `socks5/socks5dialer/README.md`: the section, that the proxy resolves names, what startup does and doesn't prove,
  and a VPN sidecar as the example. Done when `make lint` passes and every export has a row
- [x] 7.5 Verify `socks5/socks5dialer`
- [x] 7.6 Refuse a password that's empty or longer than 255 bytes, under `password`, as the dialer is built, and keep the last good
  one when a file rotates to such a one. Test both, with dials that go on working through a bad rotation, and that no error or record
  holds the password or its length. Say it in the README, `Config`'s godoc and the delta. Done when they pass, and 7.5 passes again

## 8. Tier 4: the whole of it

- [x] 8.1 Repeat the trial of design.md's Context through the real modules, by hand and in workspace mode: an fx app with
  Redis, Postgres, MySQL, AMQP and HTTP clients, `mode: ssh` against OpenSSH and `mode: socks5` against a proxy, to servers
  only the far side resolves, with the SSH server restarted halfway. Write the results into design.md. Done when every
  client works before and after the restart, a cancelled query stops on the server, and changing `mode` alone moves the app
  to a direct connection
- [x] 8.2 `docs/dialer.md` from Decisions 1, 5, 6, 7 and 10, Decision 3's reasoning in `docs/wiring.md`, a pointer in `docs/ssh.md`
  where it says deadlines are left out, and the root README's rows and docs line. Done when each link resolves
- [x] 8.3 Link the backends from `dialer/README.md` (0.1.1 to 0.1.2), and `ssh/sshdialer` from `ssh/sshclient/README.md`
  where it says its connections refuse deadlines (0.1.0 to 0.1.1), both patch for docs, and give both backends the placement
  dialer has for `pkg docs`. Done when `make check-readmes` and the placement test pass, and both modules verify
- [x] 8.4 `make gowork`, and `cmd/pkg/VERSION` from 0.1.10 to 0.1.11 (patch: baked values and placement notes). Done when
  `make check-generated` and `make check-readmes` pass and `cmd/pkg` verifies
- [x] 8.5 Run `make sweep`. If it fails, fix, and repeat 6.7, 7.5, 8.3, 8.4 and the sweep until it passes
- [x] 8.6 `amqp/amqpclient`: a default `ReconnectInterval` of 1s, where it was 5s, with the delta's requirement, the README's row and
  an upgrade note, and a test that reads the wait from go-rabbitmq's own record. Cut the SSH server's network under the trial's app,
  with the keepalive and the interval at their defaults and shorter, and write the results into design.md. Bump
  `amqp/amqpclient/VERSION` from 0.3.0 to 0.4.0 (minor: a behaviour change). Done when it verifies and `make sweep` passes
