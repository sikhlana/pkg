// Package httpratelimit limits how often a client may call a route: handlers take a named [Limiter] from [Limiters]
// in their constructor and attach its Echo middleware to the routes it guards. Each limiter is a token bucket per key,
// with limits the operator sets by name, kept in a cache instance the operator names so every replica shares them.
package httpratelimit
