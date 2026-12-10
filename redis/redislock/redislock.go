// Package redislock is a lock connector that keeps leases in Redis, standalone, Sentinel or Cluster, each under a key
// named by a required prefix and the lock name, so services sharing one Redis never contend for each other's names.
// Its [Module] registers the connector as redis, for lock's mode to select.
package redislock
