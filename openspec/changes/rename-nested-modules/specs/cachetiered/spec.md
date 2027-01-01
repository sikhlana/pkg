# Spec Delta

## REMOVED Requirements

### Requirement: The tiered store sits in front of another registered store

**Reason**: The module is now `cache/tieredcache`, whose spec holds this requirement.
**Migration**: Import `go.saifmahmud.name/pkg/cache/tieredcache`. Operator config stays the same.

### Requirement: L1 copies never outlive their value

**Reason**: The module is now `cache/tieredcache`, whose spec holds this requirement.
**Migration**: Import `go.saifmahmud.name/pkg/cache/tieredcache`. Operator config stays the same.

### Requirement: Changes drop stale copies on every replica

**Reason**: The module is now `cache/tieredcache`, whose spec holds this requirement.
**Migration**: Import `go.saifmahmud.name/pkg/cache/tieredcache`. Operator config stays the same.

### Requirement: Counters and compare-and-swap go to L2

**Reason**: The module is now `cache/tieredcache`, whose spec holds this requirement.
**Migration**: Import `go.saifmahmud.name/pkg/cache/tieredcache`. Operator config stays the same.

### Requirement: The store meets the cache contract

**Reason**: The module is now `cache/tieredcache`, whose spec holds this requirement.
**Migration**: Import `go.saifmahmud.name/pkg/cache/tieredcache`. Operator config stays the same.

### Requirement: Drops reach every layer over the changed instance

**Reason**: The module is now `cache/tieredcache`, whose spec holds this requirement and has a drop's instance match exactly.
**Migration**: Import `go.saifmahmud.name/pkg/cache/tieredcache`. Operator config stays the same.

### Requirement: A drop naming no instance reaches every layer

**Reason**: Only a replica running cachetiered before 0.5.0 sends one, on cachetiered's topic, which tieredcache doesn't listen on.
**Migration**: None needed. Copies such a replica leaves stale lapse within the L1 cap.

### Requirement: L1's budget is a size

**Reason**: The module is now `cache/tieredcache`, whose spec holds this requirement.
**Migration**: Import `go.saifmahmud.name/pkg/cache/tieredcache`. Operator config stays the same.

### Requirement: A tiered instance's store is pinned

**Reason**: The module is now `cache/tieredcache`, whose spec holds this requirement.
**Migration**: Import `go.saifmahmud.name/pkg/cache/tieredcache`. Operator config stays the same.
