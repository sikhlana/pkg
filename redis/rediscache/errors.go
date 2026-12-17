package rediscache

import "errors"

var (
	// ErrInvalidKeyPrefix fails validation, under cache.<name>.redis.key_prefix, for a prefix holding a character other
	// than a letter, a digit, "-", "_" or ".", such as a colon, which would let one service's prefix and cache key make
	// another's key.
	ErrInvalidKeyPrefix = errors.New("invalid key prefix")

	// ErrDuplicateKeyPrefix fails startup when two instances resolving to redis share one non-empty key prefix,
	// whichever are used, since their keys and flushes would collide on a shared server. The error carries the prefix
	// and both instance names.
	ErrDuplicateKeyPrefix = errors.New("duplicate key prefix")

	// errNotOpen is what a call returns on a store no [Store.Open] has succeeded on yet.
	errNotOpen = errors.New("redis cache store not opened")
)
