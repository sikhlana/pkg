// Package cachetiered is a layered cache store: a bounded in-process copy (L1), a [cache.Memory], in front of
// another declared instance (L2), so most reads skip the network. Every change broadcasts a drop of the key it touched,
// naming the instance beneath, to the service's other replicas, whose layers over that instance drop their copies. Its
// [Module] registers the tiered store, which builds one store per instance [ProvideInstance] declares, for cache's
// caches to use by name.
package cachetiered
