// Package rediscache is a cache connector that keeps values in Redis, standalone, Sentinel or Cluster, each under a
// key named by a required prefix, a cache segment and the cache key, so services sharing one Redis never read each
// other's values, and a service's cache keys never meet its redislock leases. Its [Module] registers the connector as
// redis, for cache's mode to select.
package rediscache
