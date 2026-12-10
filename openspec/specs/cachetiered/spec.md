# cachetiered Specification

## Purpose

Puts a bounded in-process copy (L1) in front of another cache store (L2), so most reads skip the network, and keeps
the copies of a service's replicas in step through broadcast.

## Requirements

### Requirement: The tiered store sits in front of another registered store

The module SHALL register a cache connector named `tiered`, whose section names the mode of another registered store
as its L2. An unset or unknown L2, or an L2 that is itself layered, SHALL fail startup. Reads SHALL check L1, then L2,
copying an L2 hit into L1; writes and removals SHALL reach L2 before L1. Registered but not selected, it SHALL open
nothing and drop nothing.

#### Scenario: An L2 hit is served from L1 next time

- **WHEN** a value is in L2 only, is read once, and L2 is then changed behind the store's back
- **THEN** a second read within the L1 cap returns the first value

#### Scenario: An L2 of tiered fails startup

- **WHEN** the `tiered` section names `tiered` as its L2
- **THEN** startup fails

### Requirement: L1 copies never outlive their value

L1 SHALL keep copies within a byte budget the operator may set, and SHALL keep each copy no longer than a lifetime cap
the operator may set, nor longer than the lifetime the value has left in L2 or was written with.

#### Scenario: A copy of a nearly expired value expires with it

- **WHEN** the L1 cap is 30 seconds and a value with 100 milliseconds left in L2 is read into L1
- **THEN** a read after 200 milliseconds reports it missing

### Requirement: Changes drop stale copies on every replica

Every write, removal and flush, and every compare-and-swap and increment that may have written, SHALL broadcast a drop
of the affected key, or of every key for a flush, to the service's replicas, each of which SHALL drop its L1 copy; a
replica SHALL skip its own. A lost drop, or a broadcast failing after L2 accepted the change, SHALL leave a stale copy
no longer than the L1 cap, and a failed broadcast SHALL not fail the change.

#### Scenario: A write on one replica drops another's copy

- **WHEN** two replicas have read a key into L1 and one stores a new value under it
- **THEN** the other replica's next read returns the new value

#### Scenario: A change that wrote nothing broadcasts nothing

- **WHEN** a compare-and-swap doesn't swap, or an increment finds no counter or is refused as not an integer or as an
  overflow
- **THEN** no drop is broadcast, while one that fails with an unknown outcome broadcasts a drop

#### Scenario: A failed broadcast doesn't fail the write

- **WHEN** broadcasting the drop fails after L2 stored a value
- **THEN** the write reports success and the value reads back from L2

### Requirement: Counters and compare-and-swap go to L2

Incrementing and compare-and-swap SHALL run on L2 only, so they stay atomic across replicas, and SHALL drop the key's
L1 copies.

#### Scenario: Increments on two replicas lose nothing

- **WHEN** two replicas each increment one counter fifty times
- **THEN** it reads 100 on both

### Requirement: The store meets the cache contract

The tiered store SHALL pass the cache store conformance suite over the `memory` store as L2.

#### Scenario: Conformance over memory

- **WHEN** the suite runs against a tiered store whose L2 is a memory store
- **THEN** every case passes
