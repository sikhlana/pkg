package amqpfaults

import (
	"errors"

	"go.saifmahmud.name/pkg/faults"
)

// The sentinels for failures only AMQP reports. Access refused (403) and not allowed (530) match the shared
// faults.ErrAccessDenied.
var (
	// ErrConnectionForced is a connection the broker closed, such as on shutdown or an operator's request (320).
	ErrConnectionForced = errors.New("connection forced")
	// ErrInternalError is a broker that hit an internal error and closed the connection (541).
	ErrInternalError = errors.New("internal error")
	// ErrClosed is amqp.ErrClosed: a call on a channel or connection that isn't open. Its fault's code is CLOSED.
	ErrClosed = errors.New("closed")
	// ErrResourceLocked is an exclusive queue held by another connection (405). The lock holds until that connection
	// closes, so back off before retrying, despite the Contention category's retry straight away.
	ErrResourceLocked = errors.New("resource locked")
	// ErrResourceError is the broker's own resource error (506): it ran out of a resource it needed for the call.
	ErrResourceError = errors.New("resource error")
	// ErrPreconditionFailed is a declare whose arguments differ from the existing entity's, or another call the
	// broker's state forbids, such as acknowledging an unknown delivery tag (406).
	ErrPreconditionFailed = errors.New("precondition failed")
	// ErrContentTooLarge is a message body larger than the broker accepts, as brokers other than RabbitMQ report it
	// (311). RabbitMQ closes the channel with 406, precondition failed, which matches ErrPreconditionFailed.
	ErrContentTooLarge = errors.New("content too large")
	// ErrNotFound is a call naming a queue or exchange that doesn't exist (404).
	ErrNotFound = errors.New("not found")
	// ErrInvalidPath is a connection to a virtual host that doesn't exist, as brokers other than RabbitMQ report it
	// (402). RabbitMQ refuses a missing virtual host with 530, not allowed, which matches faults.ErrAccessDenied.
	ErrInvalidPath = errors.New("invalid path")
	// ErrNoRoute is a mandatory message the broker returned because no queue was bound to take it (312), given by
	// FromReturn.
	ErrNoRoute = errors.New("no route")
)

// closedCode is the fault code for amqp.ErrClosed, so a log line never confuses it with a server's 504.
const closedCode = "CLOSED"

// Error is an AMQP failure turned into a fault by From or FromReturn. It matches its code's sentinel with errors.Is,
// shared or this package's own, and unwraps to the error From was given. Its message holds the sentinel's text, or
// the category's name for a return with an unmapped code, and the reply code, and never the broker's reason text.
type Error struct {
	sentinel error
	code     string
	category faults.Category
	err      error
}

// Error returns the fault's message, such as "not found (AMQP 404)".
func (e *Error) Error() string {
	name := e.category.String()

	if e.sentinel != nil {
		name = e.sentinel.Error()
	}

	if e.code == closedCode {
		return name + " (" + e.code + ")"
	}

	return name + " (AMQP " + e.code + ")"
}

// Is reports whether target is the sentinel of the fault's code. A return with an unmapped code matches no sentinel.
func (e *Error) Is(target error) bool {
	return e.sentinel != nil && target == e.sentinel
}

// Unwrap returns the error From was given, or nil for a fault FromReturn built.
func (e *Error) Unwrap() error {
	return e.err
}

// FaultCode returns the reply code, or CLOSED for amqp.ErrClosed.
func (e *Error) FaultCode() string {
	return e.code
}

// Category returns the fault's category.
func (e *Error) Category() faults.Category {
	return e.category
}
