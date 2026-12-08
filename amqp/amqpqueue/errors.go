package amqpqueue

import "errors"

var (
	// ErrInvalidRetryTier fails validation, under amqp.retry_tiers[i], for a tier that isn't a positive whole number
	// of seconds, since each tier names its retry queue in seconds.
	ErrInvalidRetryTier = errors.New("retry tier not a positive whole number of seconds")

	// ErrSendNotOpen fails opening a receiving half while the connector's send half isn't open, since every settlement
	// but an acknowledgement republishes through it, and fails a send or a republish once the send half has closed.
	// queue's runner opens the send half first and closes it last.
	ErrSendNotOpen = errors.New("send half not open")

	// ErrUnconfirmed is a publish's failure when the channel gave no confirmation, as one whose confirm mode isn't back
	// on yet after a reconnect does: the message may have gone out. It's tried again until the publish's context ends.
	ErrUnconfirmed = errors.New("message published without a confirmation")

	// ErrNacked is a send's or a republish's failure when the message kept getting a negative confirmation until the
	// send's context ended: the broker refused it, or its channel shut down before confirming.
	ErrNacked = errors.New("message not confirmed by the broker")
)
