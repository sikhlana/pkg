# tieredcache Specification

## Purpose

Puts a bounded in-process copy (L1) in front of another cache store (L2), so most reads skip the network, and keeps
the copies of a service's replicas in step through broadcast.

## Requirements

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

### Requirement: Drops reach every layer over the changed instance

A drop SHALL name the instance beneath the tiered instance whose change broadcast it, and on every replica each
tiered instance over that instance SHALL drop its copy, the sender's own sibling layers included; tiered instances over
other instances SHALL keep theirs. A tiered store, built by the module or by hand, SHALL take a drop only when both
name the same instance beneath, exactly, or neither names one.

#### Scenario: Two layers over one instance stay in step

- **GIVEN** two replicas each run tiered instances `app` and `sessions`, both over `shared`, both holding a copy of
  the key `user:1`
- **WHEN** one replica stores a new value under `user:1` through `app`
- **THEN** both replicas' `sessions` copies and the other replica's `app` copy are dropped

#### Scenario: A drop spares layers over another instance

- **GIVEN** replicas run tiered instances `app` over `shared` and `local` over `fast`, both holding a copy of `user:1`
- **WHEN** one replica stores a new value under `user:1` through `app`
- **THEN** every `local` copy stays

#### Scenario: A store built by hand takes only its own instance's drops

- **GIVEN** a tiered store built without the module, over the instance `shared`, holding copies of `user:1` to `user:4`
- **WHEN** it receives a drop of `user:1` that names `fast`, one of `user:2` that names no instance, one of `user:3` that
  names `SHARED`, and one of `user:4` that names `shared`
- **THEN** it drops its copy of `user:4` and keeps the other three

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

### Requirement: A tiered instance's store is pinned

Every tiered instance SHALL be pinned to the tiered store, needing no `store` in its entry; a `store` naming any other
store SHALL fail startup with `ErrPinnedStore`. The tiered store SHALL serve only instances pinned to it, and SHALL
never be among the stores a plain instance's `store` resolves among.

#### Scenario: A tiered instance needs no store key

- **GIVEN** an app listing the memory store, rediscache's Module and tieredcache's Module, with the instance hot
  declared as tiered over sessions and no `store` in hot's entry
- **WHEN** the app starts and a value is read through the cache over hot
- **THEN** it's read through hot's L1 over sessions

#### Scenario: Another store for a tiered instance fails startup

- **GIVEN** the instance hot declared as tiered over sessions
- **WHEN** hot's entry has `store: redis`
- **THEN** startup fails with `ErrPinnedStore`, naming hot, redis and tiered

#### Scenario: Listing the tiered store leaves other instances' choices alone

- **GIVEN** an app listing only the memory store and tieredcache's Module, with the instance limiter declared plainly
- **WHEN** limiter leaves `store` unset
- **THEN** limiter resolves to memory
