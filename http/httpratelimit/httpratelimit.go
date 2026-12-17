// Package httpratelimit limits how often a client may call a route: the developer declares each limiter with
// [DeclareLimiter], and handlers take one from [Limiters] in their constructor and attach its Echo middleware to the
// routes it guards. Each limiter is a token bucket per key, with limits the operator sets by name, kept in a cache
// instance the developer names so every replica shares them.
package httpratelimit
