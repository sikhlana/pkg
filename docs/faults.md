# Faults

`faults`, `postgres/postgresfaults`, `mysql/mysqlfaults`, `redis/redisfaults` and `amqp/amqpfaults` turn the codes Postgres, MySQL, Redis and RabbitMQ report into errors a caller can match and classify. Each module's README lists what it maps and shows how to use it: [faults](../faults/README.md), [postgresfaults](../postgres/postgresfaults/README.md), [mysqlfaults](../mysql/mysqlfaults/README.md), [redisfaults](../redis/redisfaults/README.md) and [amqpfaults](../amqp/amqpfaults/README.md). This page says why they're shaped the way they are. The full discussion, including every code checked against the servers' sources, is in the [add-faults](../openspec/changes/archive/2026-12-07-add-faults/design.md) change.

## Three layers

A fault answers three questions, each at its own layer:

- **Which failure?** A sentinel per code, matched with `errors.Is`: `faults.ErrDeadlock`, `postgresfaults.ErrStarting`. The constitution wants documented failure modes as sentinels, and they are the one thing every caller can match without knowing a store.
- **What code, exactly?** The store module's `*Error` carries the raw code (`FaultCode`), for logs and metrics, and unwraps to the driver's own error, so `errors.AsType[*pgconn.PgError]` and `errors.Is(err, redis.Nil)` keep working on a fault.
- **How do I retry?** A `faults.Category`, read through `faults.CategoryOf` from any store's fault without importing that store's module.

A sentinel lives in `faults` when two or more stores report the failure (a unique violation, a deadlock, a lock that couldn't be taken, access denied, no rows), so a store-agnostic caller, such as an HTTP mapper turning a duplicate into a 409, imports `faults` alone. A sentinel only one store has, such as `redisfaults.ErrWrongType`, lives in that store's module. When a second store comes to report a store-only failure, its sentinel moves to `faults`, which breaks the store module's API, so it's a minor bump before 1.0.

## Categories, not a transient flag

The categories are Contention (retry the whole transaction straight away), Capacity (back off), Unavailable (reconnect, wait longer), Timeout (the caller decides), and Constraint, Input, Missing and Denied (never). `Transient()` is true for the first four, as a default a caller can override with the sentinel or the code.

A single "is it transient?" bool was the obvious alternative. Go deprecated `net.Error.Temporary()` in 1.18 because "temporary" had no clear meaning and most errors claiming it weren't retryable, and a bool can't tell a deadlock, retried at once, from a broker shutting down, retried after reconnecting. The category is the decision a retry loop or an AMQP consumer actually makes.

The retry unit for Contention is the whole transaction, not the failed statement: a MySQL deadlock has already rolled the transaction back, so retrying the statement alone would run it outside any transaction.

A category is only as good as the codes behind it, so a few codes whose class suggests a category are left out on purpose. Postgres's class 40 has no fallback, and 08007 is left out of class 08, because both can mean the commit happened, and retrying would write twice. 53400 is left out of class 53, because a configured limit fails the same statement every time. Redis's EXECABORT keeps its sentinel but is Unknown unless the reply quotes a cause: Redis discards a transaction the same way for an invalid command and for a write to a replica, and only the queued command's own error tells them apart. A code that passes through has no category at all, which is safer than a wrong one.

## Messages carry no values

A fault's message is the sentinel's text and the code: `unique violation (SQLSTATE 23505, constraint users_email_key)`, `invalid value (MySQL error 1292)`, `wrong type (WRONGTYPE)`. Driver messages repeat the offending value ("Duplicate entry 'alice@example.com'", "Incorrect datetime value: '2026-13-01'"), Redis replies can quote keys, and AMQP reasons name queues, and a fault is going to end up in logs. It's the same reasoning that keeps those messages off the data clients' spans ([data-clients.md](./data-clients.md#what-goes-on-spans)). The Postgres constraint name stays, since it's schema rather than data; MySQL puts its constraint name only in the message, after the value, so mysqlfaults has none.

## No method is named Code

`httpproblem` takes a problem's code from the outermost error with a `Code() string` method, and its status, title, detail and the rest the same way. A fault named its code method `Code`, returned unhandled from a handler, would publish `40P01` as the problem's code. So the method is `FaultCode`, and no fault method shares a name with an httpproblem interface: an unhandled fault renders as a plain 500 with nothing from the database in it. Each store module's tests check this, on the fault and on the driver error it wraps, so a rename can't bring it back.

## Translation is explicit

Callers call `From(err)` where they make the call, rather than the clients translating errors for them. pgxpool has no hook that can replace an error, and sqlc and every caller want the concrete `*pgxpool.Pool`, so Postgres can't translate inside the client; doing it only for MySQL would make the stores behave differently. Context a caller wraps around the driver error before calling `From` stays in the chain but not in the message, which is why the godoc says to call it at the call site.

llmclient is the exception: it categorises its own errors, with no fault module and no `From`. Nothing stops it, since it makes those errors itself and owns both providers, and it gives every categorisable per-call failure a category before returning it, so a queue consumer reads `faults.CategoryOf` straight off a model call; the [llmclient README](../llm/llmclient/README.md#failure-categories) lists those it leaves uncategorised. Why it's shaped that way is in [llm.md](./llm.md#failures-carry-a-fault-category).

Network and context failures (a dial error, a caller's own deadline) carry no store code and pass through, checked with `errors.Is` and `net.Error` as everywhere else.

## Codes by exact match

Redis faults are mapped by exact match on the reply's first word, the same word `Code` returns and the clients' spans record, so the mapping and the spans come from one parse. go-redis's `HasErrorPrefix` would make `BUSY` match `BUSYKEY`, and its `Is*Error` helpers fall back to matching any error's message, Redis or not, so an unrelated "unauthenticated" error would become access denied. MySQL's 1290 is read-only only when its message names the `--read-only` or `--super-read-only` option; the option is matched alone because the rest of the message is translated under a non-English `lc_messages`.

## What the broker actually sends

RabbitMQ doesn't use every AMQP reply code the way the specification describes. It refuses a missing virtual host with 530 rather than 402, and an oversized message with 406 rather than 311, so those faults are Denied and Constraint on RabbitMQ; the 402 and 311 sentinels stay for other brokers. An unroutable mandatory publish comes back as a return rather than an error, so amqpfaults has `FromReturn` beside `From`.
