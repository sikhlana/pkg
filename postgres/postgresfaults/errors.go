package postgresfaults

import (
	"errors"
	"strings"

	"go.saifmahmud.name/pkg/faults"
)

// The sentinels for failures only Postgres reports. Failures other stores report too match the shared sentinels in
// faults, such as faults.ErrUniqueViolation.
var (
	// ErrExclusionViolation is a write that would break an exclusion constraint (SQLSTATE 23P01).
	ErrExclusionViolation = errors.New("exclusion violation")
	// ErrSerializationFailure is a serializable or repeatable-read transaction that lost to a concurrent one
	// (SQLSTATE 40001). Retry the whole transaction.
	ErrSerializationFailure = errors.New("serialization failure")
	// ErrQueryCanceled is a statement cancelled by statement_timeout or by a cancel request (SQLSTATE 57014). Postgres
	// reports both the same way. With pgx's default context handling, a caller's own cancelled or expired context
	// returns a context error, which From passes through; a pool built with pgconn's CancelRequestContextWatcherHandler
	// sends a cancel request instead, so the caller's own deadline comes back as 57014. Check ctx.Err() before retrying
	// a Timeout fault.
	ErrQueryCanceled = errors.New("query canceled")
	// ErrStarting is a server that isn't accepting connections yet, such as one starting up or recovering
	// (SQLSTATE 57P03).
	ErrStarting = errors.New("starting")
	// ErrIdleTimeout is a connection the server closed for sitting idle: past idle_session_timeout (SQLSTATE 57P05),
	// or past idle_in_transaction_session_timeout inside a transaction (SQLSTATE 25P03). After 25P03 the transaction
	// is lost, so retry it whole on a new connection, not just its last statement.
	ErrIdleTimeout = errors.New("idle timeout")
)

// noRowsCode is the fault code for sql.ErrNoRows, which carries no SQLSTATE.
const noRowsCode = "NO_ROWS"

// Error is a Postgres failure turned into a fault by From. It matches its code's sentinel with errors.Is, shared or
// this package's own, and unwraps to the error From was given. Its message holds the sentinel's text, or the
// category's name for a code mapped by its class alone, the SQLSTATE and the constraint's name, and never the
// driver's message, which repeats values.
type Error struct {
	sentinel   error
	code       string
	category   faults.Category
	constraint string
	err        error
}

// Error returns the fault's message, such as "unique violation (SQLSTATE 23505, constraint users_email_key)".
func (e *Error) Error() string {
	var b strings.Builder

	if e.sentinel != nil {
		b.WriteString(e.sentinel.Error())
	} else {
		b.WriteString(e.category.String())
	}

	b.WriteString(" (")

	if e.code == noRowsCode {
		b.WriteString(e.code)
	} else {
		b.WriteString("SQLSTATE " + e.code)
	}

	if e.constraint != "" {
		b.WriteString(", constraint " + e.constraint)
	}

	b.WriteString(")")

	return b.String()
}

// Is reports whether target is the sentinel of the fault's code. A fault mapped by its SQLSTATE's class alone
// matches no sentinel.
func (e *Error) Is(target error) bool {
	return e.sentinel != nil && target == e.sentinel
}

// Unwrap returns the error From was given.
func (e *Error) Unwrap() error {
	return e.err
}

// FaultCode returns the SQLSTATE, or NO_ROWS for sql.ErrNoRows.
func (e *Error) FaultCode() string {
	return e.code
}

// Category returns the fault's category.
func (e *Error) Category() faults.Category {
	return e.category
}

// Constraint returns the name of the constraint Postgres reported, or "" when it reported none.
func (e *Error) Constraint() string {
	return e.constraint
}
