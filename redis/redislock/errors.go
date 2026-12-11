package redislock

import "errors"

var (
	// errNotOpen is what a call returns on a store no [Store.Open] has succeeded on yet.
	errNotOpen = errors.New("redis lock store not opened")

	// ErrInvalidKeyPrefix fails validation, under redis.key_prefix, for a prefix holding a character other than a
	// letter, a digit, "-", "_" or ".", such as a colon, which would let one service's prefix and lock name make
	// another's key.
	ErrInvalidKeyPrefix = errors.New("invalid key prefix")

	// ErrNoAnswer is the error an acquire, refresh or release returns when its context reaches its deadline before
	// Redis answers, beside go-redis's own error where there is one. A refresh's or release's matches
	// [context.DeadlineExceeded] too; an acquire's never does, so lock reports a Redis that didn't answer within a wait
	// apart from a busy name.
	ErrNoAnswer = errors.New("no answer from redis before the deadline")
)
