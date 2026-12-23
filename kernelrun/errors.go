package kernelrun

import (
	"context"
	"errors"
	"fmt"
)

var (
	// ErrNoRunners is returned by Run for an app that registers no runners.
	ErrNoRunners = errors.New("no runners")

	// ErrDuplicateRunner is returned by Run for an app that registers two runners under one name.
	ErrDuplicateRunner = errors.New("duplicate runner name")

	// ErrInvalidRunner is returned by Run for a runner with an empty name or a nil Func.
	ErrInvalidRunner = errors.New("invalid runner")

	// ErrCheck is matched by every failure of Run's runner check: ErrNoRunners, ErrDuplicateRunner and
	// ErrInvalidRunner.
	ErrCheck = errors.New("runner check failed")

	// ErrExited is the crash a runner that exits through runtime.Goexit, without returning, becomes. Run wraps it with
	// the runner's name.
	ErrExited = errors.New("exited without returning")

	// ErrPanicked is matched by the crash a runner's recovered panic becomes. Run wraps it with the runner's name.
	ErrPanicked = errors.New("panicked")

	// ErrInterrupted is matched by the crash a one-shot runner becomes when the caller's context stops it, and by
	// [Run]'s error when the caller's context ends the start of an app with a one-shot runner. Either error also
	// matches the context's cause, and the crash matches what the runner returned. Run wraps the crash with the
	// runner's name.
	ErrInterrupted = errors.New("interrupted")
)

// checkError is a failure of Run's runner check. It matches ErrCheck and unwraps to the specific check sentinel.
type checkError struct {
	err error
}

// Error returns "checking runners: " followed by the check's failure.
func (e *checkError) Error() string {
	return "checking runners: " + e.err.Error()
}

// Is reports whether target is ErrCheck.
func (*checkError) Is(target error) bool {
	return target == ErrCheck
}

// Unwrap returns the check's failure.
func (e *checkError) Unwrap() error {
	return e.err
}

// returnedError is the cause Run cancels the runners' context with when one returns, so a runner's outcome can tell
// a sibling's return from the caller's context ending. It matches context.Canceled, as the context's Err does.
type returnedError struct {
	runner string
}

// Error returns "runner <name> returned: context canceled".
func (e *returnedError) Error() string {
	return "runner " + e.runner + " returned: " + context.Canceled.Error()
}

// Is reports whether target is context.Canceled.
func (*returnedError) Is(target error) bool {
	return target == context.Canceled
}

// panicError is the crash a runner's recovered panic becomes.
type panicError struct {
	value any
	stack []byte
}

// Error returns "panic: " followed by the panic's value.
func (e *panicError) Error() string {
	return fmt.Sprintf("panic: %v", e.value)
}

// Is reports whether target is ErrPanicked.
func (*panicError) Is(target error) bool {
	return target == ErrPanicked
}
