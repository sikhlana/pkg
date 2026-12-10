package rediscache

import "errors"

// ErrInvalidKeyPrefix fails validation, under redis.key_prefix, for a prefix holding a character other than a letter,
// a digit, "-", "_" or ".", such as a colon, which would let one service's prefix and cache key make another's key.
var ErrInvalidKeyPrefix = errors.New("invalid key prefix")
