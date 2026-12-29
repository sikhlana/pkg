# redis/redisfaults

Turns Redis error replies, and go-redis's nil reply and failed transaction, into faults: each common failure matches a named sentinel with `errors.Is`, carries the [faults](../../faults/README.md) category that says how to retry it, and has a message that never repeats the reply's text, which can quote the command's keys and values. go-redis's error stays in the chain, so `errors.Is(err, redis.Nil)` keeps working.

## Configuration

None. `redisfaults` is a set of plain functions and sentinels with nothing for an operator to set.

## Exported Members

| Name | Description |
|------|-------------|
| From | Turns an error into an \*Error when its chain holds redis.Nil, redis.TxFailedErr, or a redis.Error reply whose code word is mapped. Returns nil for nil, and any other error as it is, including one whose chain already holds an \*Error. |
| Code | Returns the code word of the redis.Error reply in an error's chain, such as WRONGTYPE or ERR, mapped or not, or an empty string when there's no reply or its first word isn't shaped like a code. Gives none for redis.Nil and redis.TxFailedErr. |
| Error | A Redis failure turned into a fault. It matches its code's sentinel, shared or this package's own, and unwraps to the error From was given. |
| Error.Error | The fault's message: the sentinel's text and the code, such as wrong type (WRONGTYPE). Never the reply's text. |
| Error.Is | Reports whether a target is the sentinel of the fault's code. |
| Error.Unwrap | Returns the error From was given. |
| Error.FaultCode | Returns the reply's code word, ERR for the max clients reply, or NIL and TXFAILED for go-redis's nil reply and failed transaction. Implements faults.FaultCoder. |
| Error.Category | Returns the fault's faults.Category. Implements faults.Categorizer. |
| ErrNil | go-redis's nil reply, redis.Nil: the key or field doesn't exist. |
| ErrTxFailed | go-redis's redis.TxFailedErr: a watched key changed, so the transaction didn't run. |
| ErrWrongType | A command run against a key holding another type. |
| ErrBusyGroup | A consumer group created under a name that already exists. |
| ErrNoGroup | A stream command naming a consumer group or key that doesn't exist. |
| ErrNoScript | An EVALSHA whose script isn't loaded. |
| ErrExecAbort | An EXEC discarded because Redis refused a queued command, or the EXEC itself. |
| ErrCrossSlot | A multi-key command whose keys hash to different cluster slots. |
| ErrOutOfMemory | A write refused because the server reached maxmemory. |
| ErrBusy | A server busy running a script or function. |
| ErrLoading | A server still loading its dataset into memory. |
| ErrMasterDown | A replica that has lost its master and won't serve stale data. |
| ErrNoReplicas | A write refused because fewer replicas than min-replicas-to-write are connected. |
| ErrTryAgain | A multi-key command during a slot migration. |
| ErrClusterDown | A cluster that can't serve the command's slot. |

The mapped failures. A sentinel written faults.Err... lives in [faults](../../faults/README.md), since other stores report the same failure; the rest live here:

| Sentinel | Matches | Category |
|----------|---------|----------|
| ErrNil | redis.Nil, fault code NIL | Missing |
| ErrTxFailed | redis.TxFailedErr, fault code TXFAILED | Contention |
| ErrWrongType | WRONGTYPE | Constraint |
| ErrBusyGroup | BUSYGROUP | Constraint |
| ErrNoGroup | NOGROUP | Missing |
| ErrNoScript | NOSCRIPT | Missing |
| ErrExecAbort | EXECABORT | Unknown, or the category of the refusal the reply quotes |
| ErrCrossSlot | CROSSSLOT | Input |
| ErrOutOfMemory | OOM | Capacity |
| ErrBusy | BUSY | Capacity |
| faults.ErrTooManyConnections | ERR max number of clients reached, fault code ERR | Capacity |
| ErrLoading | LOADING | Unavailable |
| faults.ErrReadOnly | READONLY | Unavailable |
| ErrMasterDown | MASTERDOWN | Unavailable |
| ErrNoReplicas | NOREPLICAS | Unavailable |
| ErrTryAgain | TRYAGAIN | Unavailable |
| ErrClusterDown | CLUSTERDOWN | Unavailable |
| faults.ErrAccessDenied | NOAUTH, WRONGPASS, NOPERM | Denied |

A reply matches by its code word exactly, so BUSY doesn't match BUSYKEY. Any other reply passes through unchanged, ERR replies included: ERR is the generic prefix for every kind of failure, and only max clients, which has no code of its own, is mapped from it (a cluster node's "max number of clients + cluster connections reached" too). An error that holds no Redis reply passes through whatever its message says, so another service's "unauthenticated" is never mistaken for a Redis one. The "unauthenticated" reply Redis sends when a password changes under an open connection has no code word, so it passes through too. MOVED and ASK aren't mapped: go-redis follows them itself.

Redis discards a whole transaction when it refuses any command in it, whether the command is invalid or the server can't take it for now, such as at maxmemory or on a replica. EXEC then says only "because of previous errors", so the fault's category is Unknown. The refusal is on the queued command: call From on each returned command's Err for its category. When Redis refuses EXEC itself, the reply quotes the refusal, and the fault takes its category from that.

A fault's code and `Code` differ for go-redis's own errors: the faults of redis.Nil and redis.TxFailedErr report NIL and TXFAILED, while `Code`, which reports the server's reply word, gives none for them.

## Usage

### Standalone

Call `From` where the call is made, so the fault's message is the whole message and the caller's own context goes around it. A cache miss is the common case, and `ErrNil` names it:

```go
func (c *Cache) Session(ctx context.Context, id string) (Session, bool, error) {
	data, err := c.rdb.Get(ctx, "session:"+id).Bytes()

	switch err := redisfaults.From(err); {
	case errors.Is(err, redisfaults.ErrNil):
		return Session{}, false, nil
	case err != nil:
		return Session{}, false, fmt.Errorf("getting session: %w", err)
	}

	return decodeSession(data), true, nil
}
```

`errors.Is(err, redis.Nil)` still matches the fault, so existing checks keep working.

Retry a WATCH transaction on contention, which is what `ErrTxFailed` is, from its category:

```go
err := redisfaults.From(c.rdb.Watch(ctx, incr, key))

if category, ok := faults.CategoryOf(err); ok && category == faults.Contention {
	return retry(ctx, incr)
}
```

Match a shared failure with faults alone, whichever store reported it:

```go
if errors.Is(err, faults.ErrReadOnly) {
	return reconnect(ctx)
}
```

A fault adds nothing to an HTTP problem: none of its methods is one httpproblem reads, so a fault returned unhandled from a handler renders as a plain 500. Which faults mean what to a client is the app's choice, per endpoint, with an error of its own:

```go
type busyError struct{ err error }

func (e *busyError) Error() string   { return "busy" }
func (e *busyError) Unwrap() error   { return e.err }
func (e *busyError) StatusCode() int { return http.StatusServiceUnavailable }

if category, ok := faults.CategoryOf(err); ok && category.Transient() {
	return &busyError{err: err}
}
```

### With fx

Nothing to wire: `redisfaults` has no Module and holds no state. Call `From` beside the client that [redis/redisclient](../redisclient/README.md) provides. The client doesn't translate errors itself, so every store behaves the same: translation happens at the call site.
