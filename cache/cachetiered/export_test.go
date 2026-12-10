package cachetiered

import "go.saifmahmud.name/pkg/cache"

// Stripe returns the stripe of keys s, a store the connector opened, guards key's copies with, for tests that need
// two keys whose changes don't discard each other's copies.
func Stripe(s cache.Store, key string) int {
	return s.(*store).stripe(key) //nolint:forcetypeassert // Only the connector's stores reach it.
}
