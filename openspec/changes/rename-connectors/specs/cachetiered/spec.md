# Spec Delta

## MODIFIED Requirements

### Requirement: The tiered store sits in front of another registered store

The module SHALL register a cache store named `tiered`, whose section names the mode of another registered store
as its L2. An unset or unknown L2, or an L2 that is itself layered, SHALL fail startup. Reads SHALL check L1, then L2,
copying an L2 hit into L1; writes and removals SHALL reach L2 before L1. Registered but not selected, it SHALL open
nothing and drop nothing.

#### Scenario: An L2 hit is served from L1 next time

- **WHEN** a value is in L2 only, is read once, and L2 is then changed behind the store's back
- **THEN** a second read within the L1 cap returns the first value

#### Scenario: An L2 of tiered fails startup

- **WHEN** the `tiered` section names `tiered` as its L2
- **THEN** startup fails
