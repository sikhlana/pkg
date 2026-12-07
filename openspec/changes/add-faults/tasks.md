# Tasks

## 1. Groundwork

- [ ] 1.1 Before writing code, check design.md's Context and Decision 7 against the pinned drivers in the module cache (pgx v5.13.0, go-sql-driver/mysql v1.11.0, go-redis v9.24.1, amqp091-go v1.12.0):
  - every mapped code and its meaning;
  - go-redis's `redis.Nil` and `redis.TxFailedErr`, the exact text of the max clients reply, and that a reply's code word is what `redis.Error`'s message starts with;
  - that amqp091-go v1.12.0 exports the reply-code constants and `ErrClosed`;
  - that go-rabbitmq v0.16.1's `Return` embeds `amqp.Return`;
  - how to build a `redis.Error` in a test, since `proto.RedisError` is internal.

  Then decide MySQL 1290 (map it only for `read-only` and `super-read-only`, read from the message, or leave it out). Record the findings and the decision in design.md under "Decided during implementation". Verify each claim against the source, not the docs.

## 2. faults

- [ ] 2.1 Create the module: `go.mod` (no requirements beyond testify for tests), `VERSION` 0.1.0, and the package doc in `faults.go`. Register it in `go.work` and add its root README row, alphabetically. Verify `go build ./...` and `go mod tidy` leave no diff.
- [ ] 2.2 Add `category.go`: `Category` with `Unknown` as its zero value, the eight constants, `String` (lower-case names, `unknown` for any value outside the set) and `Transient` per design.md Decision 2. Verify with a table test covering every constant's name and `Transient`, and a value outside the set.
- [ ] 2.3 Add `errors.go`: the shared sentinels, every `faults.Err...` in design.md Decision 7's tables, each a noun-phrase message ("unique violation"). Verify they're distinct with `errors.Is` in a table test; their matching codes are tested in the store modules, where they're returned.
- [ ] 2.4 Add the interfaces `Categorizer` and `FaultCoder`, and `CategoryOf` and `CodeOf`, which take the outermost error implementing each, per Decision 3. Verify with tests for a wrapped implementer, two nested implementers (the outer wins), an error joined with `errors.Join`, and an ordinary error (none).
- [ ] 2.5 Write `README.md`: overview, Configuration (none), Exported Members, a table of the shared sentinels with the stores and codes that match each, Usage (Standalone: matching a shared sentinel and classifying an error from any store, choosing a retry per category; With fx: nothing to wire). Verify the tables have no backticks in cells and equal column counts.

## 3. postgres/postgresfaults

- [ ] 3.1 Create the module: `go.mod` (faults, pgx v5 at postgresclient's version, testify), `VERSION` 0.1.0, the package doc. Register it in `go.work` and add its root README row. Verify `go build ./...` and `go mod tidy` leave no diff.
- [ ] 3.2 Add `errors.go`: the sentinels only Postgres maps and `*Error`, whose `Is` matches the code's sentinel, shared or its own, (its `Is`, `Unwrap`, `Error`, `FaultCode`, `Category` and `Constraint`) per design.md Decisions 1, 4, 6 and 7; and `postgresfaults.go`'s `From` and `Code` per Decision 5, with the class fallback. Verify with tests built on `*pgconn.PgError` for every spec scenario, a table test for every mapped code's sentinel and category, one unmapped code per fallback class, 40003 and 08P01 passing through, `sql.ErrNoRows` and `pgx.ErrNoRows` giving `faults.ErrNoRows` while still matching `sql.ErrNoRows`, every shared code matching its `faults` sentinel, `errors.AsType[*pgconn.PgError]` on a fault, and an `*Error` that satisfies none of seven local interfaces mirroring httpproblem's (`Code`, `StatusCode`, `Title`, `Detail`, `Type`, `Instance`, `Extensions`), nor does the driver error it wraps.
- [ ] 3.3 Write `README.md`: overview, Configuration (none), Exported Members, a table of mapped codes with their sentinels (shared ones written as faults.Err...) and categories, the class fallback, Usage (Standalone: translating at the call site in a repository, matching a sentinel, reading the constraint, and mapping a fault to a problem in the app; With fx: nothing to wire). Verify the tables have no backticks in cells and equal column counts.

## 4. mysql/mysqlfaults

- [ ] 4.1 Create the module: `go.mod` (faults, go-sql-driver/mysql at mysqlclient's version, testify), `VERSION` 0.1.0, the package doc. Register it in `go.work` and add its root README row. Verify `go build ./...` and `go mod tidy` leave no diff.
- [ ] 4.2 Add `errors.go` (the sentinels only MySQL maps, and `*Error`, matching the code's sentinel, shared or its own, with `Is`, `Unwrap`, `Error`, `FaultCode` and `Category`) and `mysqlfaults.go`'s `From` and `Code`, per design.md Decisions 1 and 4 to 7 and task 1.1's decision on 1290. Verify with tests built on `*mysql.MySQLError` for every spec scenario, a table test for every mapped number, `mysql.ErrInvalidConn` passing through, `sql.ErrNoRows` giving `faults.ErrNoRows`, every shared code matching its `faults` sentinel, and an `*Error` that satisfies none of seven local interfaces mirroring httpproblem's (`Code`, `StatusCode`, `Title`, `Detail`, `Type`, `Instance`, `Extensions`), nor does the driver error it wraps.
- [ ] 4.3 Write `README.md` as task 3.3 does, without constraint names, saying why MySQL has none. Verify the tables have no backticks in cells and equal column counts.

## 5. redis/redisfaults

- [ ] 5.1 Create the module: `go.mod` (faults, go-redis v9 at redisclient's version, testify), `VERSION` 0.1.0, the package doc. Register it in `go.work` and add its root README row. Verify `go build ./...` and `go mod tidy` leave no diff.
- [ ] 5.2 Add `errors.go` (the sentinels only Redis maps, and `*Error`, matching the code's sentinel, shared or its own) and `redisfaults.go`'s `From` and `Code`, mapping by exact match on the code word `Code` returns, with max clients matched only after `errors.AsType[redis.Error]` succeeds, per design.md Decision 7; no `HasErrorPrefix` and no go-redis predicates. `Code` carries redisclient's code-shape check. Verify with tests for every spec scenario, a table test for every mapped code, `redis.Nil` and `redis.TxFailedErr` (fault codes `NIL` and `TXFAILED`, `Code` none), `BUSYKEY` passing through, a reply starting with data, another `ERR` reply passing through, a non-Redis error whose message contains "unauthenticated" or "max number of clients" passing through, `errors.Is(fault, redis.Nil)`, and an `*Error` that satisfies none of seven local interfaces mirroring httpproblem's (`Code`, `StatusCode`, `Title`, `Detail`, `Type`, `Instance`, `Extensions`), nor does the driver error it wraps.
- [ ] 5.3 Write `README.md` as task 3.3 does, without constraint names, including the cache-miss pattern with `ErrNil`. Verify the tables have no backticks in cells and equal column counts.

## 6. amqp/amqpfaults

- [ ] 6.1 Create the module: `go.mod` (faults, amqp091-go v1.12.0, testify), `VERSION` 0.1.0, the package doc. Register it in `go.work` and add its root README row. Verify `go build ./...` and `go mod tidy` leave no diff.
- [ ] 6.2 Add `errors.go` (the sentinels only AMQP maps, and `*Error`, matching the code's sentinel, shared or its own) and `amqpfaults.go`'s `From`, `FromReturn` and `Code` per design.md Decisions 5 and 7, matching `amqp.ErrClosed` by identity with fault code `CLOSED`. Verify with tests built on `*amqp.Error` and `amqp.Return` for every spec scenario, a table test for every mapped code, a server's 504 passing through, an unmapped return (Unknown, no sentinel, nil `Unwrap`), and an `*Error` that satisfies none of seven local interfaces mirroring httpproblem's (`Code`, `StatusCode`, `Title`, `Detail`, `Type`, `Instance`, `Extensions`), nor does the driver error it wraps.
- [ ] 6.3 Write `README.md` as task 3.3 does, without constraint names, including handling a return from go-rabbitmq (`r.Return`). Verify the tables have no backticks in cells and equal column counts.

## 7. The clients read codes through their faults modules

These tasks wait for the faults modules' releases: each go.mod requires the published version before merge, and go.work resolves it locally until then.

- [ ] 7.1 postgresclient: `spanerrors.go` takes the code from `postgresfaults.Code`; add an integration test (skipped under `-short`) where a duplicate key insert through a named client's pool translates to `ErrUniqueViolation`; add a line to the README pointing at postgresfaults for classifying errors. Bump `VERSION` by patch (0.1.0 to 0.1.1): the new requirement raises no existing requirement's minor or the go directive, so the release floor stays at patch. Verify the existing span tests pass unchanged and the new integration test runs with Docker.
- [ ] 7.2 mysqlclient: as 7.1, with `mysqlfaults.Code` and a duplicate entry giving `ErrUniqueViolation`. Bump `VERSION` by patch (0.1.0 to 0.1.1). Verify as 7.1.
- [ ] 7.3 redisclient: as 7.1, with `redisfaults.Code` replacing `replyPrefix` and `isErrorCode`, and a GET on a hash key giving `ErrWrongType`. Bump `VERSION` by patch (0.1.0 to 0.1.1). Verify as 7.1.

## 8. Verification

- [ ] 8.1 In `faults`: `modernize -fix ./...`, `golangci-lint run --fix ./...`, a no-fix re-run if files changed, `go test ./...`, then `govulncheck ./...`. Verify every step exits 0.
- [ ] 8.2 In `postgres/postgresfaults`: the chain as 8.1. Verify every step exits 0.
- [ ] 8.3 In `mysql/mysqlfaults`: the chain as 8.1. Verify every step exits 0.
- [ ] 8.4 In `redis/redisfaults`: the chain as 8.1. Verify every step exits 0.
- [ ] 8.5 In `amqp/amqpfaults`: the chain as 8.1. Verify every step exits 0.
- [ ] 8.6 In `postgres/postgresclient`: the chain as 8.1, with Docker running. Verify every step exits 0.
- [ ] 8.7 In `mysql/mysqlclient`: the chain as 8.1, with Docker running. Verify every step exits 0.
- [ ] 8.8 In `redis/redisclient`: the chain as 8.1, with Docker running. Verify every step exits 0.
- [ ] 8.9 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat the affected 8.x task and 8.9 until it passes.

## Workflow follow-up

- Merge in three pull requests, one per release tier (design.md Migration Plan): `faults`; the four store modules; the clients.
- At archive, roll design.md's durable rationale into `docs/faults.md` and link it from the root README.
