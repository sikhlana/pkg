# Tasks

## 1. Groundwork

- [x] 1.1 Before writing code, check design.md's Context and Decision 7 against the pinned drivers in the module cache (pgx v5.13.0, go-sql-driver/mysql v1.11.0, go-redis v9.24.1, amqp091-go v1.12.0; amqpfaults' pin later moved to v1.14.0, see design.md's "Decided during implementation"):
  - every mapped code and its meaning;
  - go-redis's `redis.Nil` and `redis.TxFailedErr`, the exact text of the max clients reply, and that a reply's code word is what `redis.Error`'s message starts with;
  - that amqp091-go v1.12.0 exports the reply-code constants and `ErrClosed`;
  - that go-rabbitmq v0.16.1's `Return` embeds `amqp.Return`;
  - how to build a `redis.Error` in a test, since `proto.RedisError` is internal.

  Then decide MySQL 1290 (map it only for `read-only` and `super-read-only`, read from the message, or leave it out). Record the findings and the decision in design.md under "Decided during implementation". Verify each claim against the source, not the docs.

## 2. faults

- [x] 2.1 Create the module: `go.mod` (no requirements beyond testify for tests), `VERSION` 0.1.0, and the package doc in `faults.go`. Register it in `go.work` and add its root README row, alphabetically. Verify `go build ./...` and `go mod tidy` leave no diff.
- [x] 2.2 Add `category.go`: `Category` with `Unknown` as its zero value, the eight constants, `String` (lower-case names, `unknown` for any value outside the set) and `Transient` per design.md Decision 2. Verify with a table test covering every constant's name and `Transient`, and a value outside the set.
- [x] 2.3 Add `errors.go`: the shared sentinels, every `faults.Err...` in design.md Decision 7's tables, each a noun-phrase message ("unique violation"). Verify they're distinct with `errors.Is` in a table test; their matching codes are tested in the store modules, where they're returned.
- [x] 2.4 Add the interfaces `Categorizer` and `FaultCoder`, and `CategoryOf` and `CodeOf`, which take the outermost error implementing each, per Decision 3. Verify with tests for a wrapped implementer, two nested implementers (the outer wins), an error joined with `errors.Join`, and an ordinary error (none).
- [x] 2.5 Write `README.md`: overview, Configuration (none), Exported Members, a table of the shared sentinels with the stores and codes that match each, Usage (Standalone: matching a shared sentinel and classifying an error from any store, choosing a retry per category; With fx: nothing to wire). Verify the tables have no backticks in cells and equal column counts.

## 3. postgres/postgresfaults

- [x] 3.1 Create the module: `go.mod` (faults, pgx v5 at postgresclient's version, testify), `VERSION` 0.1.0, the package doc. Register it in `go.work` and add its root README row. Verify `go build ./...` and `go mod tidy` leave no diff.
- [x] 3.2 Add `errors.go`: the sentinels only Postgres maps and `*Error`, whose `Is` matches the code's sentinel, shared or its own, (its `Is`, `Unwrap`, `Error`, `FaultCode`, `Category` and `Constraint`) per design.md Decisions 1, 4, 6 and 7; and `postgresfaults.go`'s `From` and `Code` per Decision 5, with the class fallback. Verify with tests built on `*pgconn.PgError` for every spec scenario, a table test for every mapped code's sentinel and category, one unmapped code per fallback class, 40003 and 08P01 passing through, `sql.ErrNoRows` and `pgx.ErrNoRows` giving `faults.ErrNoRows` while still matching `sql.ErrNoRows`, every shared code matching its `faults` sentinel, `errors.AsType[*pgconn.PgError]` on a fault, and an `*Error` that satisfies none of seven local interfaces mirroring httpproblem's (`Code`, `StatusCode`, `Title`, `Detail`, `Type`, `Instance`, `Extensions`), nor does the driver error it wraps.
- [x] 3.3 Write `README.md`: overview, Configuration (none), Exported Members, a table of mapped codes with their sentinels (shared ones written as faults.Err...) and categories, the class fallback, Usage (Standalone: translating at the call site in a repository, matching a sentinel, reading the constraint, and mapping a fault to a problem in the app; With fx: nothing to wire). Verify the tables have no backticks in cells and equal column counts.

## 4. mysql/mysqlfaults

- [x] 4.1 Create the module: `go.mod` (faults, go-sql-driver/mysql at mysqlclient's version, testify), `VERSION` 0.1.0, the package doc. Register it in `go.work` and add its root README row. Verify `go build ./...` and `go mod tidy` leave no diff.
- [x] 4.2 Add `errors.go` (the sentinels only MySQL maps, and `*Error`, matching the code's sentinel, shared or its own, with `Is`, `Unwrap`, `Error`, `FaultCode` and `Category`) and `mysqlfaults.go`'s `From` and `Code`, per design.md Decisions 1 and 4 to 7 and task 1.1's decision on 1290. Verify with tests built on `*mysql.MySQLError` for every spec scenario, a table test for every mapped number, `mysql.ErrInvalidConn` passing through, `sql.ErrNoRows` giving `faults.ErrNoRows`, every shared code matching its `faults` sentinel, and an `*Error` that satisfies none of seven local interfaces mirroring httpproblem's (`Code`, `StatusCode`, `Title`, `Detail`, `Type`, `Instance`, `Extensions`), nor does the driver error it wraps.
- [x] 4.3 Write `README.md` as task 3.3 does, without constraint names, saying why MySQL has none. Verify the tables have no backticks in cells and equal column counts.

## 5. redis/redisfaults

- [x] 5.1 Create the module: `go.mod` (faults, go-redis v9 at redisclient's version, testify), `VERSION` 0.1.0, the package doc. Register it in `go.work` and add its root README row. Verify `go build ./...` and `go mod tidy` leave no diff.
- [x] 5.2 Add `errors.go` (the sentinels only Redis maps, and `*Error`, matching the code's sentinel, shared or its own) and `redisfaults.go`'s `From` and `Code`, mapping by exact match on the code word `Code` returns, with max clients matched only after `errors.AsType[redis.Error]` succeeds, per design.md Decision 7; no `HasErrorPrefix` and no go-redis predicates. `Code` carries redisclient's code-shape check. Verify with tests for every spec scenario, a table test for every mapped code, `redis.Nil` and `redis.TxFailedErr` (fault codes `NIL` and `TXFAILED`, `Code` none), `BUSYKEY` passing through, a reply starting with data, another `ERR` reply passing through, a non-Redis error whose message contains "unauthenticated" or "max number of clients" passing through, `errors.Is(fault, redis.Nil)`, and an `*Error` that satisfies none of seven local interfaces mirroring httpproblem's (`Code`, `StatusCode`, `Title`, `Detail`, `Type`, `Instance`, `Extensions`), nor does the driver error it wraps.
- [x] 5.3 Write `README.md` as task 3.3 does, without constraint names, including the cache-miss pattern with `ErrNil`. Verify the tables have no backticks in cells and equal column counts.

## 6. amqp/amqpfaults

- [x] 6.1 Create the module: `go.mod` (faults, amqp091-go v1.14.0, amqpclient's version, testify), `VERSION` 0.1.0, the package doc. Register it in `go.work` and add its root README row. Verify `go build ./...` and `go mod tidy` leave no diff.
- [x] 6.2 Add `errors.go` (the sentinels only AMQP maps, and `*Error`, matching the code's sentinel, shared or its own) and `amqpfaults.go`'s `From`, `FromReturn` and `Code` per design.md Decisions 5 and 7, matching `amqp.ErrClosed` by identity with fault code `CLOSED`. Verify with tests built on `*amqp.Error` and `amqp.Return` for every spec scenario, a table test for every mapped code, a server's 504 passing through, an unmapped return (Unknown, no sentinel, nil `Unwrap`), and an `*Error` that satisfies none of seven local interfaces mirroring httpproblem's (`Code`, `StatusCode`, `Title`, `Detail`, `Type`, `Instance`, `Extensions`), nor does the driver error it wraps.
- [x] 6.3 Write `README.md` as task 3.3 does, without constraint names, including handling a return from go-rabbitmq (`r.Return`). Verify the tables have no backticks in cells and equal column counts.

## 7. The clients read codes through their faults modules

These tasks wait for the faults modules' releases: each go.mod requires the published version, which a workspace can't resolve before it exists, so the branch is verified with an uncommitted go.work that replaces the unpublished versions with their directories (design.md, Decided during implementation), and these tasks merge in their own pull request once the store modules are published.

- [x] 7.1 postgresclient: `spanerrors.go` takes the code from `postgresfaults.Code`; add an integration test (skipped under `-short`) where a duplicate key insert through a named client's pool translates to `ErrUniqueViolation`; add a line to the README pointing at postgresfaults for classifying errors. Bump `VERSION` by minor (0.1.0 to 0.2.0): gorelease asks for a minor whenever a requirement is added, and this adds postgresfaults (and faults). Verify the existing span tests pass unchanged and the new integration test runs with Docker.
- [x] 7.2 mysqlclient: as 7.1, with `mysqlfaults.Code` and a duplicate entry giving `ErrUniqueViolation`. Bump `VERSION` by minor (0.1.0 to 0.2.0), for the added requirements. Verify as 7.1.
- [x] 7.3 redisclient: as 7.1, with `redisfaults.Code` replacing `replyPrefix` and `isErrorCode`, and a GET on a hash key giving `ErrWrongType`. Bump `VERSION` by minor (0.1.0 to 0.2.0), for the added requirements. Verify as 7.1.

## 8. Verification

- [x] 8.1 In `faults`: `modernize -fix ./...`, `golangci-lint run --fix ./...`, a no-fix re-run if files changed, `go test ./...`, then `govulncheck ./...`. Verify every step exits 0.
- [x] 8.2 In `postgres/postgresfaults`: the chain as 8.1. Verify every step exits 0.
- [x] 8.3 In `mysql/mysqlfaults`: the chain as 8.1. Verify every step exits 0.
- [x] 8.4 In `redis/redisfaults`: the chain as 8.1. Verify every step exits 0.
- [x] 8.5 In `amqp/amqpfaults`: the chain as 8.1. Verify every step exits 0.
- [x] 8.6 In `postgres/postgresclient`: the chain as 8.1, with Docker running. Verify every step exits 0.
- [x] 8.7 In `mysql/mysqlclient`: the chain as 8.1, with Docker running. Verify every step exits 0.
- [x] 8.8 In `redis/redisclient`: the chain as 8.1, with Docker running. Verify every step exits 0.
- [x] 8.9 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat the affected 8.x task and 8.9 until it passes.

## 9. Review fixes (round 1)

- [x] 9.1 mysqlfaults: remove `ErrLockTimeout`; map 1205 and 3572 to `faults.ErrLockNotAvailable`, and 1216 and 1217 to `faults.ErrForeignKeyViolation`; match 1290's option token alone. Update `faults.ErrLockNotAvailable`'s godoc, both READMEs, the specs and design.md. Verify with table test rows for 1205, 1216, 1217, a German and an older-form 1290 message.
- [x] 9.2 Docs: amqpfaults `ErrInvalidPath` (RabbitMQ sends 530 for a missing vhost), postgresfaults 25006 (also a client READ ONLY transaction, cap retries), faults README retry example (Timeout returns), redisfaults README retry prose (contention). Verify the README tables still pass the table check.
- [x] 9.3 Re-run the verification chain on faults, postgresfaults, mysqlfaults, redisfaults, amqpfaults and mysqlclient, then the short sweep across go.work.

## 10. Review fixes (round 2)

- [x] 10.1 mysqlfaults: map 1364 to `faults.ErrNotNullViolation`, and 1292 and 1265 to `faults.ErrInvalidValue`. Verify with table-test rows and a test that each fault's message drops the value; update both READMEs and design.md.
- [x] 10.2 postgresclient and redisclient: make the integration tests' message checks able to fail (the raw error carries the value or reply text, the fault's message doesn't). Verify with Docker.
- [x] 10.3 Docs: amqpfaults `ErrResourceError` (no channels example; `amqp.ErrChannelMax` passes through, with a test), postgresfaults `ErrQueryCanceled` (check `ctx.Err()` before retrying), design.md's 1290 finding, task 1.1's amqp091-go note.
- [x] 10.4 Re-run the verification chain on faults, postgresfaults, mysqlfaults, amqpfaults, postgresclient and redisclient, then the short sweep across go.work.

## 11. Review fixes (round 3)

- [x] 11.1 Bump postgresclient, mysqlclient and redisclient to 0.2.0 (minor: gorelease asks for one when a requirement is added) and correct tasks 7.1 to 7.3.
- [x] 11.2 Map Postgres 28000 and MySQL 1143, 1227, 1698 and 3118 to `faults.ErrAccessDenied`; Postgres 57P05 and 25P03 to a new `postgresfaults.ErrIdleTimeout`; Redis NOREPLICAS to a new `redisfaults.ErrNoReplicas`. Verify with table-test rows; update the READMEs and design.md.
- [x] 11.3 Docs: amqpfaults `ErrContentTooLarge` (RabbitMQ sends 406 for an oversized message).
- [x] 11.4 Re-run the verification chain on faults, postgresfaults, mysqlfaults, redisfaults, amqpfaults and the three clients, then the short sweep across go.work.

## 12. Review fixes (round 4)

- [x] 12.1 postgresfaults: exclude 08007 and 53400 from the class fallbacks (they pass through). Verify with pass-through tests; update the README class table and design.md.
- [x] 12.2 mysqlclient: assert the raw driver error holds the value before checking the fault's message drops it. Verify with Docker.
- [x] 12.3 Re-run the verification chain on postgresfaults and mysqlclient, then the short sweep across go.work.

## 13. Review fixes (round 5)

- [x] 13.1 postgresfaults: name the 08007 and 53400 exclusions in From's godoc and the spec, with a spec scenario for 08007.
- [x] 13.2 Docs: retry the whole transaction on Contention, `faults.ErrDeadlock` and `faults.ErrLockNotAvailable`; back off on amqpfaults `ErrResourceLocked`.
- [x] 13.3 Re-run the verification chain on faults, postgresfaults and amqpfaults, then the short sweep across go.work.

## Workflow follow-up

- Merge in three pull requests, one per release tier (design.md Migration Plan): `faults`; the four store modules; the clients.
- At archive, roll design.md's durable rationale into `docs/faults.md` and link it from the root README.
