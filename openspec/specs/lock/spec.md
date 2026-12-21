# lock Specification

## Purpose

Lets processes take named lease locks so only one of them runs a piece of work at a time, on a store the operator
selects from those the app registers.

## Requirements

### Requirement: One owner holds a name at a time

A lock SHALL be held by at most one owner at a time for as long as its lease lasts, across every process using the
same selected store. Each lock handle SHALL be its own owner, so two handles for one name exclude each
other even within one process.

#### Scenario: A second owner is refused while the first holds the name

- **WHEN** one handle acquires a name and a second handle for the same name tries to acquire it before the lease ends
- **THEN** the second attempt reports not acquired, without an error

#### Scenario: Different names don't exclude each other

- **WHEN** two handles acquire two different names
- **THEN** both are acquired

### Requirement: A handle that holds its lock refuses to acquire it again

Acquiring, with or without a wait, and running a function on a handle that already holds its lock SHALL fail with
`ErrAlreadyHeld` without reaching the store, so a handle shared by two goroutines never gives two winners and a run
never releases a hold its caller took. The handle SHALL count as holding only until its lease's confirmed expiry, and
releasing (even when the release fails) or a refresh reporting the lease lost SHALL let it acquire again.

#### Scenario: A second acquire on the same handle fails

- **WHEN** a handle acquires its lock and the same handle tries to acquire it again
- **THEN** the second attempt fails with `ErrAlreadyHeld` and the lease is unchanged

#### Scenario: Run on a held handle doesn't release the outer hold

- **WHEN** a handle acquires its lock and then runs a function on the same handle
- **THEN** the run fails with `ErrAlreadyHeld`, the function isn't called, and the handle still holds the lock

#### Scenario: A handle whose lease expired without release acquires again

- **WHEN** a handle acquires its lock, neither refreshes nor releases it, and the TTL passes
- **THEN** the next acquire on the same handle reaches the store and is acquired

### Requirement: A lease ends at its TTL unless refreshed

A lock SHALL stop excluding others once its TTL has passed since it was last acquired or refreshed, so a crashed
holder never blocks a name for longer than its TTL.

#### Scenario: An expired lease can be taken

- **WHEN** a holder neither refreshes nor releases its lock and the TTL passes
- **THEN** another owner can acquire the name

### Requirement: Refresh extends only a lease still held

Refreshing SHALL reset the lease to its full TTL from now while the handle still holds the name, and SHALL report not
held, changing nothing, when the lease has expired or another owner holds the name, even if nobody took it after it
expired.

#### Scenario: Refreshing a held lease keeps it

- **WHEN** a holder refreshes before its TTL passes
- **THEN** the refresh reports held and the name stays excluded for another full TTL

#### Scenario: Refreshing an expired lease doesn't take it back

- **WHEN** a holder refreshes after its TTL has passed and nobody else took the name
- **THEN** the refresh reports not held, and the name stays free

### Requirement: Release frees only the caller's own lease

Releasing SHALL free the name only while the handle holds it, and SHALL report whether it did. Releasing a name the
handle doesn't hold, including one another owner took after the handle's lease expired, SHALL change nothing.

#### Scenario: A stale holder can't free the new owner's lock

- **WHEN** a first holder's lease expires, a second owner acquires the name, and the first holder releases
- **THEN** the release reports not held and the second owner still holds the name

### Requirement: Acquiring can wait for a name

A caller SHALL be able to wait up to a given duration for a held name. The wait SHALL end with the lock acquired, with
`ErrNotAcquired` when the duration passes first, or with the context's error when the context ends first.

#### Scenario: A waiter gets the name once it's released

- **WHEN** a caller waits five seconds for a held name and the holder releases it after one second
- **THEN** the caller acquires it within the wait

#### Scenario: The wait runs out

- **WHEN** a caller waits for a name whose holder keeps it beyond the wait
- **THEN** the call fails with `ErrNotAcquired`

### Requirement: Run holds the lock around a function

Running a function under a lock SHALL acquire the lock, call the function, and release the lock when the function
returns or panics, re-raising the panic afterwards. When another owner holds the name, it SHALL not call the function
and SHALL report that it didn't run, without an error. A variant SHALL wait for the name first, as acquiring with a
wait does.

#### Scenario: The lock is released after the function returns

- **WHEN** a function run under a lock returns an error
- **THEN** the run returns that error and the name is free afterwards

#### Scenario: The lock is released after a panic

- **WHEN** a function run under a lock panics
- **THEN** the name is free afterwards and the panic propagates to the caller

#### Scenario: A held name skips the function

- **WHEN** a function is run under a lock another owner holds
- **THEN** the function isn't called and the run reports it didn't run, with no error

### Requirement: Run keeps the lease alive and cancels the function when it's lost

While a function runs under a lock, its lease SHALL be refreshed before it expires. When a refresh reports the lease
lost, or refreshes fail until a third of the TTL before the lease's last confirmed expiry (measured from when the last
successful acquire or refresh was sent), the function's context SHALL be cancelled with cause `ErrLeaseLost`, and the
run SHALL return an error matching `ErrLeaseLost`.

#### Scenario: A long function keeps its lock

- **WHEN** a function runs for three times its lock's TTL
- **THEN** no other owner can acquire the name until it returns

#### Scenario: A lost lease cancels the function

- **WHEN** the store loses the lease while the function runs
- **THEN** the function's context is cancelled with cause `ErrLeaseLost` and the run's error matches `ErrLeaseLost`

#### Scenario: Failing refreshes cancel before the lease ends

- **WHEN** every refresh errors while a function runs under a lock with a TTL of three seconds
- **THEN** the function's context is cancelled with cause `ErrLeaseLost` no later than two seconds after the lock was
  acquired

#### Scenario: A hanging refresh doesn't delay the cancel

- **WHEN** a refresh blocks without returning while a function runs under a lock with a TTL of three seconds
- **THEN** the function's context is cancelled with cause `ErrLeaseLost` no later than two seconds after the lock was
  acquired

### Requirement: Release after Run outlives the caller's context

The release after a run SHALL be attempted even when the caller's context has ended, bounded by the lease's TTL. A
release that fails SHALL be returned joined with the function's own error and logged, and the lease SHALL then end
at its TTL.

#### Scenario: A cancelled caller still releases

- **WHEN** a function returns because its caller's context was cancelled
- **THEN** the name is free afterwards

### Requirement: A store error is never reported as acquired

Every failure the selected store reports SHALL be returned to the caller as an error, and no operation SHALL report a
lock acquired, refreshed or released when the store failed.

#### Scenario: An unreachable store refuses the lock

- **WHEN** the store fails while a caller tries to acquire a name
- **THEN** the attempt returns an error and doesn't report the lock acquired, and a run under it doesn't call the
  function

### Requirement: A run whose acquire failed releases what it may have taken

When the store's acquire fails during a run, the outcome is unknown, so the run SHALL make one owner-checked release
attempt, bounded by the lease's TTL, before returning the acquire's error, so a lease the store took despite the
error doesn't block the name for a full TTL.

#### Scenario: An acquire that errored after taking the name

- **WHEN** the store takes the name but its acquire reply fails during a run
- **THEN** the run returns the error without calling the function, and the name is free afterwards

### Requirement: Lock names and TTLs are checked

A lock name SHALL be non-empty, at most 200 bytes, and hold only letters, digits, `-`, `_`, `.` and `:`; every
operation on any other name SHALL fail with `ErrInvalidLockName` without reaching the store. Every operation on a lock
with a TTL under one millisecond SHALL fail with `ErrInvalidTTL`.

#### Scenario: A name with a space is rejected

- **WHEN** a caller acquires the name `nightly job`
- **THEN** the call fails with `ErrInvalidLockName` and the store isn't called

#### Scenario: A zero TTL is rejected

- **WHEN** a caller acquires a lock made with a TTL of zero
- **THEN** the call fails with `ErrInvalidTTL`

#### Scenario: A sub-millisecond TTL is rejected

- **WHEN** a caller runs a function under a lock made with a TTL of two nanoseconds
- **THEN** the run fails with `ErrInvalidTTL` and the function isn't called

### Requirement: The selected store opens at start and closes at stop

The selected store SHALL open when the app starts, before the app counts as started, so a store that can't reach
its backing service (its Redis, say) fails startup, and SHALL close when the app stops.

#### Scenario: An unreachable store fails startup

- **WHEN** the selected store can't reach its backing service at start
- **THEN** the app fails to start with the store's error

### Requirement: Locks are refused outside the started app

Every lock operation made before the app has started, or after it has stopped, SHALL fail with `ErrNotStarted`
without reaching the store.

#### Scenario: Acquiring before start

- **WHEN** a lock is acquired before the app has started
- **THEN** the call fails with `ErrNotStarted`

### Requirement: The local store locks within one process

The store named `local` SHALL be registered only when the app lists it; the module SHALL register no store by itself.
With `mode` `local`, locks SHALL exclude owners within the process and SHALL exclude nothing across processes.

#### Scenario: Two handles in one process exclude each other on local

- **WHEN** `mode` is `local` and two handles in one process acquire the same name
- **THEN** only the first is acquired

#### Scenario: An app that doesn't list the local store

- **WHEN** an app lists the lock module and no store, and sets `mode` to `local`
- **THEN** startup fails with `ErrNothingDeclared`, naming the module

### Requirement: Lock operations are traced and measured when the app provides telemetry

When the app provides a tracer or meter provider, acquiring (including its wait), refreshing and releasing SHALL each
record a span carrying the lock name, and acquire outcomes (acquired, held, timeout, cancelled, error), lost leases and
wait durations SHALL be counted without the lock name. Without them, nothing SHALL be recorded, and the global
providers SHALL never be used.

#### Scenario: A timed-out wait is counted

- **WHEN** the app provides a meter provider and a caller's wait for a name runs out
- **THEN** an acquire is counted with outcome `timeout`

### Requirement: Stores are registered by name and selected by mode

Each store SHALL be registered under a unique, non-empty name of lowercase letters, digits, `-` and `_`, and the
operator's `mode` SHALL select one, or the only one when unset. Startup SHALL fail when no store is
registered (`ErrNothingDeclared`), when `mode` is unset among several (`ErrChoiceRequired`) or names none
(`ErrUndeclared`), or when a name is registered twice (`ErrDuplicateStore`) or invalid (`ErrInvalidName`). A store
the mode doesn't select SHALL open nothing and validate nothing.

#### Scenario: An unknown mode fails startup

- **WHEN** the config sets `mode` to `etcd` and no store is registered under that name
- **THEN** startup fails with `ErrUndeclared` naming `etcd` and the registered stores

#### Scenario: An unselected store stays dormant

- **WHEN** a store is registered whose config section is invalid, and `mode` selects another one
- **THEN** the app starts and the unselected store opens nothing

#### Scenario: The only registered store needs no mode

- **WHEN** the app registers only the local store and leaves `mode` unset
- **THEN** the app starts and locks are kept by the local store

#### Scenario: Several stores and no mode

- **WHEN** the app registers two stores and leaves `mode` unset
- **THEN** startup fails with `ErrChoiceRequired` naming both stores

#### Scenario: A name with a capital is rejected

- **WHEN** a store is registered under the name `Redis`
- **THEN** startup fails with `ErrInvalidName`
