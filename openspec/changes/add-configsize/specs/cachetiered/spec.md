# Spec Delta

## ADDED Requirements

### Requirement: L1's budget is a size

A tiered instance's `max_size` SHALL set L1's byte budget, as text with an SI or IEC unit, such as `32MiB` or `32MB`,
or as a number of bytes, as configsize decodes it. An unset `max_size`, or zero or less, SHALL mean cache's default
budget for a memory instance.

#### Scenario: A budget with a unit evicts copies

- **GIVEN** a tiered instance whose `max_size` is `1KiB`
- **WHEN** 100 values of 100 bytes are read through it from L2, L2 then changes every one of them behind the store's
  back, and all 100 are read again within the L1 cap
- **THEN** some reads return L2's new value, because L1 kept fewer than 100 copies, and every read returns either the
  first or the new value intact
