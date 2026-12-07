package amqpfaults_test

import (
	"errors"

	"go.saifmahmud.name/pkg/amqp/amqpfaults"
	"go.saifmahmud.name/pkg/faults"
)

// asFault returns the *amqpfaults.Error in err's chain.
func asFault(err error) (*amqpfaults.Error, bool) {
	return errors.AsType[*amqpfaults.Error](err)
}

// sentinels is every sentinel an AMQP fault can match, shared or this package's own.
var sentinels = []error{
	faults.ErrAccessDenied,
	amqpfaults.ErrConnectionForced,
	amqpfaults.ErrInternalError,
	amqpfaults.ErrClosed,
	amqpfaults.ErrResourceLocked,
	amqpfaults.ErrResourceError,
	amqpfaults.ErrPreconditionFailed,
	amqpfaults.ErrContentTooLarge,
	amqpfaults.ErrNotFound,
	amqpfaults.ErrInvalidPath,
	amqpfaults.ErrNoRoute,
}
