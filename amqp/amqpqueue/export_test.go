package amqpqueue

import (
	"context"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Tier returns the tier a retry after delay waits on under cfg's tiers, without logging.
func Tier(cfg Config, delay time.Duration) time.Duration {
	r := &receiver{tiers: cfg.tiers()}

	r.capped.Store(true)

	return r.tier(delay)
}

// Retryable reports whether a publish failing with err is tried again.
func Retryable(err error) bool {
	return retryable(err)
}

// SetConsumerTimeoutMargin sets what c adds to the worker's hold on a message for each consumer's timeout. Call it
// before opening a receiving half.
func SetConsumerTimeoutMargin(c *Connector, d time.Duration) {
	c.margin = d
}

// Confirmed waits for confirms as a publish does.
func Confirmed(ctx context.Context, confirms []*amqp.DeferredConfirmation) error {
	return confirmed(ctx, confirms)
}
