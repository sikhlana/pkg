package redisbroadcast

import "errors"

// ErrInvalidChannelPrefix fails validation, under redis.channel_prefix, for a prefix holding a character other than a
// letter, a digit, "-", "_" or ".", such as a colon, which would let one service's prefix and topic make another's
// channel.
var ErrInvalidChannelPrefix = errors.New("invalid channel prefix")
