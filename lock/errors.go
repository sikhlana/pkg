package lock

import "errors"

var (
	// ErrUnknownMode fails startup when [Config.Mode] names no registered connector, or is empty. The error carries the
	// mode and the registered names.
	ErrUnknownMode = errors.New("unknown lock mode")

	// ErrDuplicateConnector fails startup when two connectors are registered under one name. The error carries the
	// name.
	ErrDuplicateConnector = errors.New("duplicate connector name")

	// ErrInvalidName fails startup for a [ProvideConnector] given an empty name, or one with a character other than a
	// letter, a digit, "-", "_" or ".". The error carries the name.
	ErrInvalidName = errors.New("invalid connector name")

	// ErrInvalidLockName is returned by every operation on a lock whose name is empty, longer than 200 bytes, or holds
	// a character other than a letter, a digit, "-", "_", "." or ":". The store isn't called. The error carries the
	// name.
	ErrInvalidLockName = errors.New("invalid lock name")

	// ErrInvalidTTL is returned by every operation on a lock whose TTL is under one millisecond. The store isn't
	// called. The error carries the TTL.
	ErrInvalidTTL = errors.New("invalid lock ttl")

	// ErrNotStarted is returned by every lock operation while the selected connector's store isn't open, before the
	// app has started or once it has stopped. The store isn't called.
	ErrNotStarted = errors.New("locker not started")

	// ErrAlreadyHeld is returned by [Lock.TryAcquire], [Lock.Acquire], [Lock.Run] and [Lock.AcquireRun] on a handle that
	// holds its lock, or is acquiring it or running a function under it in another goroutine. The store isn't called.
	ErrAlreadyHeld = errors.New("lock already held by this handle")

	// ErrNotAcquired is returned by [Lock.Acquire] and [Lock.AcquireRun] when the wait passes before the lock is free.
	ErrNotAcquired = errors.New("lock not acquired")

	// ErrLeaseLost is the cause a function run under a lock has its context cancelled with when the lease is lost, and
	// what [Lock.Run] and [Lock.AcquireRun]'s error then matches.
	ErrLeaseLost = errors.New("lock lease lost")
)
