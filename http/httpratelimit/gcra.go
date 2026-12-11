package httpratelimit

import "time"

// decision is what the generic cell rate algorithm decides for one request.
type decision struct {
	// allowed reports whether the request is within the limit.
	allowed bool

	// next is the bucket's lifetime after an allowed request; a refusal writes nothing.
	next time.Duration

	// remaining is the whole tokens left after an allowed request, and 0 after a refusal.
	remaining int

	// retryAfter is how long until a refused request would be allowed, and 0 for an allowed one.
	retryAfter time.Duration
}

// decide applies the generic cell rate algorithm to a request on a bucket whose remaining lifetime is ttl, the
// theoretical arrival time minus now, with one token per every and room for burst. A missing bucket has a ttl of 0, a
// full bucket. The request is allowed while ttl is within the tolerance, (burst - 1) * every, and then extends the
// lifetime by every from now or from ttl, whichever is later.
func decide(ttl, every time.Duration, burst int) decision {
	tolerance := time.Duration(burst-1) * every

	if ttl > tolerance {
		return decision{retryAfter: ttl - tolerance}
	}

	next := max(ttl, 0) + every

	return decision{
		allowed:   true,
		next:      next,
		remaining: int((time.Duration(burst)*every - next) / every),
	}
}
