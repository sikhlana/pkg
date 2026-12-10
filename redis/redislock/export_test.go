package redislock

// Ended exposes ended, the error a lease call returns once its context has ended, hiding the deadline for an acquire,
// and PingEnded exposes pingEnded, for tests that can't time a reply to land at a context's end.
var (
	Ended     = ended
	PingEnded = pingEnded
)
