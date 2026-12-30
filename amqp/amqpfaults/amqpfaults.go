// Package amqpfaults turns AMQP 0-9-1 channel and connection exceptions, and messages the broker returns as
// unroutable, into faults: a named sentinel per common reply code, the shared faults.Category saying how to retry,
// and a message that never carries the broker's reason text, which names queues, exchanges and virtual hosts.
// Sentinels for failures other stores report too live in faults; those only AMQP reports live here.
package amqpfaults

import (
	"errors"
	"strconv"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.saifmahmud.name/pkg/faults"
)

// From turns err into an *Error when its chain holds amqp.ErrClosed, matched by identity, or an *amqp.Error with a
// mapped reply code. The *Error unwraps to err, so matches on the library's error still work, and its message
// replaces err's, since the reason text names the broker's resources.
//
// Anything else is returned as it is: nil, an error with an unmapped reply code, a server's 504 among them, an error
// whose chain already holds an *Error, and an error with no AMQP code, such as a dial failure or a context error.
//
// From takes what a connection's or channel's NotifyClose yields too. After a normal close that's a nil *amqp.Error,
// for which From returns nil.
//
// Call From where the call is made: context wrapped around the library's error before From stays in the chain but
// not in the message.
func From(err error) error {
	// NotifyClose yields a nil *amqp.Error after a normal close, which isn't nil once it's an error. An error wrapping one
	// is still an error, and passes through below.
	if amqpErr, ok := err.(*amqp.Error); err == nil || (ok && amqpErr == nil) { //nolint:errorlint // Only err itself.
		return nil
	}

	if _, isFault := errors.AsType[*Error](err); isFault {
		return err
	}

	// The library raises ErrClosed itself, with the code a server uses for a misused channel, so it's matched by
	// identity before the code.
	if errors.Is(err, amqp.ErrClosed) {
		return &Error{sentinel: ErrClosed, code: closedCode, category: faults.Unavailable, err: err}
	}

	amqpErr, isAMQPErr := errors.AsType[*amqp.Error](err)

	if !isAMQPErr || amqpErr == nil {
		return err
	}

	m, mapped := classify(amqpErr.Code)

	if !mapped {
		return err
	}

	return &Error{sentinel: m.sentinel, code: strconv.Itoa(amqpErr.Code), category: m.category, err: err}
}

// FromReturn turns a message the broker returned into an *Error. A return always means the message wasn't
// delivered, so it always gives one: matching ErrNoRoute, in the missing category, for reply code 312, and for any
// other code a fault in the unknown category that matches no sentinel. Its Unwrap is nil, since there's no error to
// wrap. go-rabbitmq's Return embeds amqp.Return, so pass r.Return.
func FromReturn(r amqp.Return) error {
	code := int(r.ReplyCode)

	if code == amqp.NoRoute {
		return &Error{sentinel: ErrNoRoute, code: strconv.Itoa(code), category: faults.Missing}
	}

	return &Error{code: strconv.Itoa(code), category: faults.Unknown}
}

// Code returns the reply code of the *amqp.Error in err's chain, mapped or not, or "" when the chain holds none or a nil
// one, as NotifyClose yields after a normal close. amqp.ErrClosed carries 504, which is returned here, though its
// fault's code is CLOSED.
func Code(err error) string {
	if amqpErr, isAMQPErr := errors.AsType[*amqp.Error](err); isAMQPErr && amqpErr != nil {
		return strconv.Itoa(amqpErr.Code)
	}

	return ""
}

// mapping is what a mapped reply code turns into: its sentinel and its category.
type mapping struct {
	sentinel error
	category faults.Category
}

// classify returns the mapping of a reply code, and false for a code that isn't mapped. The protocol errors (501 to
// 505, 540) are client bugs, and 313 comes only from the immediate flag, which RabbitMQ doesn't support.
func classify(code int) (mapping, bool) {
	switch code {
	case amqp.ConnectionForced:
		return mapping{sentinel: ErrConnectionForced, category: faults.Unavailable}, true
	case amqp.InternalError:
		return mapping{sentinel: ErrInternalError, category: faults.Unavailable}, true
	case amqp.ResourceLocked:
		return mapping{sentinel: ErrResourceLocked, category: faults.Contention}, true
	case amqp.ResourceError:
		return mapping{sentinel: ErrResourceError, category: faults.Capacity}, true
	case amqp.PreconditionFailed:
		return mapping{sentinel: ErrPreconditionFailed, category: faults.Constraint}, true
	case amqp.ContentTooLarge:
		return mapping{sentinel: ErrContentTooLarge, category: faults.Input}, true
	case amqp.NotFound:
		return mapping{sentinel: ErrNotFound, category: faults.Missing}, true
	case amqp.InvalidPath:
		return mapping{sentinel: ErrInvalidPath, category: faults.Missing}, true
	case amqp.AccessRefused, amqp.NotAllowed:
		return mapping{sentinel: faults.ErrAccessDenied, category: faults.Denied}, true
	}

	return mapping{}, false
}
