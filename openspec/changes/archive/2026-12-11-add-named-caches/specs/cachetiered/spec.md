# Spec Delta

## MODIFIED Requirements

### Requirement: The tiered store sits in front of another registered store

The module SHALL register one cache store per entry of the `tiered` section, named by the entry's key, whose `under`
names another declared instance as its L2. An unset or unknown L2, or an L2 that is itself layered, SHALL fail
startup. Reads SHALL check L1, then L2, copying an L2 hit into L1; writes and removals SHALL reach L2 before L1. An
instance no cache uses SHALL open nothing and drop nothing.

#### Scenario: An L2 hit is served from L1 next time

- **WHEN** a value is in L2 only, is read once, and L2 is then changed behind the store's back
- **THEN** a second read within the L1 cap returns the first value

#### Scenario: An L2 of tiered fails startup

- **WHEN** a `tiered` instance names another `tiered` instance as its L2
- **THEN** startup fails

## ADDED Requirements

### Requirement: Drops reach every layer over the changed instance

A drop SHALL name the instance beneath the tiered instance whose change broadcast it, and on every replica each
tiered instance over that instance SHALL drop its copy, the sender's own sibling layers included; tiered instances over
other instances SHALL keep theirs.

#### Scenario: Two layers over one instance stay in step

- **GIVEN** two replicas each run tiered instances `app` and `sessions`, both over `shared`, both holding a copy of
  the key `user:1`
- **WHEN** one replica stores a new value under `user:1` through `app`
- **THEN** both replicas' `sessions` copies and the other replica's `app` copy are dropped

#### Scenario: A drop spares layers over another instance

- **GIVEN** replicas run tiered instances `app` over `shared` and `local` over `fast`, both holding a copy of `user:1`
- **WHEN** one replica stores a new value under `user:1` through `app`
- **THEN** every `local` copy stays

### Requirement: A drop naming no instance reaches every layer

A drop naming no instance, as one from a replica running an earlier version does, SHALL reach every tiered instance on
the replica. A tiered store built without the module SHALL apply the drops that name its own instance beneath, or
none.

#### Scenario: A drop from an earlier version reaches every instance

- **WHEN** a replica receives a drop of the key `user:1` that names no instance
- **THEN** every tiered instance on the replica drops its copy of `user:1`
