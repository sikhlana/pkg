package redisfaults

import (
	"errors"

	"go.saifmahmud.name/pkg/faults"
)

// The sentinels for failures only Redis reports. Failures other stores report too match the shared sentinels in
// faults: READONLY matches faults.ErrReadOnly, the max clients reply faults.ErrTooManyConnections, and NOAUTH,
// WRONGPASS and NOPERM faults.ErrAccessDenied.
var (
	// ErrNil is go-redis's nil reply, redis.Nil: the key or field doesn't exist.
	ErrNil = errors.New("nil reply")
	// ErrTxFailed is go-redis's redis.TxFailedErr: a watched key changed, so the transaction didn't run.
	ErrTxFailed = errors.New("transaction failed")
	// ErrWrongType is a command run against a key holding another type (WRONGTYPE).
	ErrWrongType = errors.New("wrong type")
	// ErrBusyGroup is a consumer group created under a name that already exists (BUSYGROUP).
	ErrBusyGroup = errors.New("busy group")
	// ErrNoGroup is a stream command naming a consumer group or key that doesn't exist (NOGROUP).
	ErrNoGroup = errors.New("no group")
	// ErrNoScript is an EVALSHA whose script isn't loaded (NOSCRIPT).
	ErrNoScript = errors.New("no script")
	// ErrExecAbort is an EXEC discarded because Redis refused a queued command or the EXEC itself (EXECABORT). The
	// refusal may pass, as READONLY does, or not, as an invalid command does; a queued command's own error says which.
	ErrExecAbort = errors.New("exec abort")
	// ErrCrossSlot is a multi-key command whose keys hash to different cluster slots (CROSSSLOT).
	ErrCrossSlot = errors.New("cross slot")
	// ErrOutOfMemory is a write refused because the server reached maxmemory (OOM).
	ErrOutOfMemory = errors.New("out of memory")
	// ErrBusy is a server busy running a script or function (BUSY).
	ErrBusy = errors.New("busy")
	// ErrLoading is a server still loading its dataset into memory (LOADING).
	ErrLoading = errors.New("loading")
	// ErrMasterDown is a replica that has lost its link to the master and won't serve stale data (MASTERDOWN).
	ErrMasterDown = errors.New("master down")
	// ErrNoReplicas is a write refused because fewer replicas than min-replicas-to-write are connected (NOREPLICAS).
	ErrNoReplicas = errors.New("no replicas")
	// ErrTryAgain is a multi-key command during a slot migration, to be retried (TRYAGAIN).
	ErrTryAgain = errors.New("try again")
	// ErrClusterDown is a cluster that can't serve the command's slot (CLUSTERDOWN).
	ErrClusterDown = errors.New("cluster down")
)

// The fault codes of go-redis's own errors, which carry no code word.
const (
	nilCode      = "NIL"
	txFailedCode = "TXFAILED"
)

// Error is a Redis failure turned into a fault by From. It matches its code's sentinel with errors.Is, shared or
// this package's own, and unwraps to the error From was given. Its message holds the sentinel's text and the code,
// and never the reply's text, which can quote the command's keys and values.
type Error struct {
	sentinel error
	code     string
	category faults.Category
	err      error
}

// Error returns the fault's message, such as "wrong type (WRONGTYPE)".
func (e *Error) Error() string {
	return e.sentinel.Error() + " (" + e.code + ")"
}

// Is reports whether target is the sentinel of the fault's code.
func (e *Error) Is(target error) bool {
	return target == e.sentinel
}

// Unwrap returns the error From was given.
func (e *Error) Unwrap() error {
	return e.err
}

// FaultCode returns the reply's code word, such as WRONGTYPE, ERR for the max clients reply, or NIL and TXFAILED for
// go-redis's nil reply and failed transaction.
func (e *Error) FaultCode() string {
	return e.code
}

// Category returns the fault's category.
func (e *Error) Category() faults.Category {
	return e.category
}
