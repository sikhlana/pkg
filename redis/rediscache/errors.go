package rediscache

import "errors"

var (
	// ErrInvalidKeyPrefix fails validation, under redis.key_prefix, for a prefix holding a character other than a
	// letter, a digit, "-", "_" or ".", such as a colon, which would let one service's prefix and cache key make
	// another's key.
	ErrInvalidKeyPrefix = errors.New("invalid key prefix")

	// errNotOpen is what a call returns on a store no [Store.Open] has succeeded on yet.
	errNotOpen = errors.New("redis cache store not opened")
)
