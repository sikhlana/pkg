# Spec Delta

## ADDED Requirements

### Requirement: A tiered instance's store is pinned

Every tiered instance SHALL be pinned to the tiered store, needing no `store` in its entry; a `store` naming any other
store SHALL fail startup with `ErrPinnedStore`. The tiered store SHALL serve only instances pinned to it, and SHALL
never be among the stores a plain instance's `store` resolves among.

#### Scenario: A tiered instance needs no store key

- **GIVEN** an app listing the memory store, rediscache's Module and cachetiered's Module, with the instance hot
  declared as tiered over sessions and no `store` in hot's entry
- **WHEN** the app starts and a value is read through the cache over hot
- **THEN** it's read through hot's L1 over sessions

#### Scenario: Another store for a tiered instance fails startup

- **GIVEN** the instance hot declared as tiered over sessions
- **WHEN** hot's entry has `store: redis`
- **THEN** startup fails with `ErrPinnedStore`, naming hot, redis and tiered

#### Scenario: Listing the tiered store leaves other instances' choices alone

- **GIVEN** an app listing only the memory store and cachetiered's Module, with the instance limiter declared plainly
- **WHEN** limiter leaves `store` unset
- **THEN** limiter resolves to memory

## MODIFIED Requirements

### Requirement: The tiered store sits in front of another registered store

Each tiered instance SHALL be declared in code, with the instance's settings naming the declared instance beneath it
as its L2, and the module SHALL build one tiered store per such instance. An unset or undeclared L2 SHALL fail
startup, and an L2 that is itself layered SHALL fail startup with `ErrLayeredUnder`. Reads SHALL check L1, then L2,
copying an L2 hit into L1; writes and removals SHALL reach L2 before L1. An instance no cache uses SHALL open nothing
and drop nothing.

#### Scenario: An L2 hit is served from L1 next time

- **WHEN** a value is in L2 only, is read once, and L2 is then changed behind the store's back
- **THEN** a second read within the L1 cap returns the first value

#### Scenario: An L2 of tiered fails startup

- **WHEN** a tiered instance is declared over another tiered instance
- **THEN** startup fails with `ErrLayeredUnder`

### Requirement: L1 copies never outlive their value

L1 SHALL keep copies within a byte budget the operator may set, and SHALL keep each copy no longer than a lifetime cap
the developer may set in the instance's settings, nor longer than the lifetime the value has left in L2 or was written
with.

#### Scenario: A copy of a nearly expired value expires with it

- **WHEN** the L1 cap is 30 seconds and a value with 100 milliseconds left in L2 is read into L1
- **THEN** a read after 200 milliseconds reports it missing

### Requirement: L1's budget is a size

A tiered instance's `tiered.max_size` SHALL set L1's byte budget, as text with an SI or IEC unit, such as `32MiB` or
`32MB`, or as a number of bytes, as configsize decodes it. An unset `max_size`, or zero or less, SHALL mean cache's
default budget for a memory instance. `max_size` SHALL be the only key of the `tiered` section; any other, such as
`under` or `max_ttl`, SHALL fail at load as an unknown key.

#### Scenario: A budget with a unit evicts copies

- **GIVEN** a tiered instance whose `tiered.max_size` is `1KiB`
- **WHEN** 100 values of 100 bytes are read through it from L2, L2 then changes every one of them behind the store's
  back, and all 100 are read again within the L1 cap
- **THEN** some reads return L2's new value, because L1 kept fewer than 100 copies, and every read returns either the
  first or the new value intact

#### Scenario: The L2 isn't operator config

- **WHEN** a tiered instance's `tiered` section holds `under`
- **THEN** loading the config fails, reporting the unknown key
