package httpratelimit

import "time"

// ResolvedEvery exposes the interval a limit resolves to, for tests.
func (c LimitConfig) ResolvedEvery() time.Duration { return c.every() }

// ResolvedBurst exposes the bucket size a limit resolves to, for tests.
func (c LimitConfig) ResolvedBurst() int { return c.burst() }

// GCRADecision exposes what decide returns, for tests.
type GCRADecision struct {
	Allowed    bool
	Next       time.Duration
	Remaining  int
	RetryAfter time.Duration
}

// Decide exposes decide, for tests.
func Decide(ttl, every time.Duration, burst int) GCRADecision {
	d := decide(ttl, every, burst)

	return GCRADecision{Allowed: d.allowed, Next: d.next, Remaining: d.remaining, RetryAfter: d.retryAfter}
}
