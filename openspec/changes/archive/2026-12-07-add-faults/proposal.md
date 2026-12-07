# Proposal

## Why

Postgres, MySQL, Redis and RabbitMQ report failures as codes (`23505`, `1062`, `WRONGTYPE`, `406`), so every caller matches raw driver errors and code numbers itself, and rebuilds the same list of which failures are worth retrying. The data clients now hand those errors out unchanged (`add-data-clients`), and the AMQP connection (`add-amqpclient`) and its publishers and consumers will need to tell a broker going away from a misconfigured queue.

## What Changes

- New module `faults`: the vocabulary shared by every store, a category per failure (contention, capacity, unavailable, timeout, constraint, input, missing, denied) that says whether and how to retry, the interfaces a fault answers through, and the sentinels for failures several stores share (a unique violation, a deadlock, access denied, no rows), so a caller can classify and match an error from any store without importing its module.
- New modules `postgres/postgresfaults`, `mysql/mysqlfaults`, `redis/redisfaults` and `amqp/amqpfaults`, each turning its driver's error into a fault:
  - each common code matches a sentinel with `errors.Is`: the shared one in `faults` when several stores report the idea (`faults.ErrUniqueViolation`), or the store's own when only it does (`redisfaults.ErrWrongType`);
  - Postgres and MySQL also turn `sql.ErrNoRows` into a fault, so "not found" classifies the same as a Redis nil reply;
  - the fault carries the raw code and its category, and still unwraps to the driver's own error, so existing `errors.As` and `errors.Is` matches keep working;
  - the fault's message never carries a value from the failed call, only the sentinel's text, the code and, for Postgres, the constraint's name, since driver messages often repeat the offending value;
  - only the common codes are mapped; anything else passes through unchanged.
- `amqp/amqpfaults` also turns a returned, unroutable message into a fault, since the broker reports it as a return rather than an error.
- `postgres/postgresclient`, `mysql/mysqlclient` and `redis/redisclient` read the code their spans record through their faults module, so a code is extracted in one place per store.

## Capabilities

### New Capabilities

- `faults`: classifying a store's failure into a category, and the retry semantics each category carries.
- `postgresfaults`: turning Postgres errors into faults by SQLSTATE.
- `mysqlfaults`: turning MySQL errors into faults by error number.
- `redisfaults`: turning Redis error replies and go-redis's own sentinels into faults.
- `amqpfaults`: turning AMQP channel and connection exceptions, and returned messages, into faults.

### Modified Capabilities

None. The client modules' spans record the same codes as before.

## Impact

- `faults`, new at 0.1.0: plain functions and types, no Module, no Config, no runner. No dependencies beyond the standard library.
- `postgres/postgresfaults`, `mysql/mysqlfaults`, `redis/redisfaults` and `amqp/amqpfaults`, new at 0.1.0: plain functions, no Module, no Config, no runner. Each requires `faults` and its own driver only: `github.com/jackc/pgx/v5`, `github.com/go-sql-driver/mysql`, `github.com/redis/go-redis/v9` and `github.com/rabbitmq/amqp091-go`, at the versions the client modules already pin.
- `postgres/postgresclient`, `mysql/mysqlclient` and `redis/redisclient`: internals only; no exported API changes. Each gains a requirement on its faults module.
- All five new modules are registered in `go.work` and given root README rows.
- `add-amqpclient` is unaffected: its connection has no spans. The publisher and consumer changes that follow it use `amqpfaults` rather than define reply-code sentinels of their own.
