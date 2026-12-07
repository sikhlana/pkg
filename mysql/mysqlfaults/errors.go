package mysqlfaults

import (
	"errors"

	"go.saifmahmud.name/pkg/faults"
)

// The sentinels for failures only MySQL reports. Failures other stores report too match the shared sentinels in
// faults, such as faults.ErrUniqueViolation.
var (
	// ErrStatementTimeout is a statement cut off at max_execution_time (error 3024).
	ErrStatementTimeout = errors.New("statement timeout")
)

// noRowsCode is the fault code for sql.ErrNoRows, which carries no error number.
const noRowsCode = "NO_ROWS"

// Error is a MySQL failure turned into a fault by From. It matches its number's sentinel with errors.Is, shared or
// this package's own, and unwraps to the error From was given. Its message holds the sentinel's text and the error
// number, and never the driver's message, which repeats values. It has no constraint name: MySQL reports one only
// inside its message, after the duplicate value.
type Error struct {
	sentinel error
	code     string
	category faults.Category
	err      error
}

// Error returns the fault's message, such as "unique violation (MySQL error 1062)".
func (e *Error) Error() string {
	if e.code == noRowsCode {
		return e.sentinel.Error() + " (" + e.code + ")"
	}

	return e.sentinel.Error() + " (MySQL error " + e.code + ")"
}

// Is reports whether target is the sentinel of the fault's error number.
func (e *Error) Is(target error) bool {
	return target == e.sentinel
}

// Unwrap returns the error From was given.
func (e *Error) Unwrap() error {
	return e.err
}

// FaultCode returns the MySQL error number, or NO_ROWS for sql.ErrNoRows.
func (e *Error) FaultCode() string {
	return e.code
}

// Category returns the fault's category.
func (e *Error) Category() faults.Category {
	return e.category
}
