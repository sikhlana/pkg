// Package rediscache is a cache store that keeps values in Redis, standalone, Sentinel or Cluster, each under a
// key named by a required prefix, a cache segment and the cache key, so services sharing one Redis never read each
// other's values, and a service's cache keys never meet its redislock leases. Its [Module] registers one store per
// instance declared under redis, for cache's caches to use by name.
package rediscache
