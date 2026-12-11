// Package cachetiered is a layered cache store: a bounded in-process copy (L1), a [cache.Memory], in front of
// another registered store (L2), so most reads skip the network. Every change broadcasts a drop of the key it touched
// to the service's other replicas, which drop their copies. Its [Module] registers the store as tiered, for
// cache's mode to select.
package cachetiered
