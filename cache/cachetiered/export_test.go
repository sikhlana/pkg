package cachetiered

import "go.saifmahmud.name/pkg/cache"

// Stripe returns the stripe of keys s, an opened tiered store, guards key's copies with, for tests that need two keys
// whose changes don't discard each other's copies.
func Stripe(s cache.Store, key string) int {
	return s.(*Store).opened.Load().stripe(key) //nolint:forcetypeassert // Only tiered stores reach it.
}
