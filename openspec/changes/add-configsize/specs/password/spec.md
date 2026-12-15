# Spec Delta

## ADDED Requirements

### Requirement: Memory is a size

The operator's `memory` SHALL take a size, as text with an SI or IEC unit, such as `128MiB` or `128MB`, or as a number
of bytes, as configsize decodes it, and the bounds on it SHALL apply to the bytes it decodes to.

#### Scenario: Memory with a unit

- **WHEN** the config sets `memory: 8MiB`
- **THEN** hashes carry 8 MiB of memory

#### Scenario: An SI unit under the floor

- **WHEN** the config sets `memory: 8MB`, which is 8,000,000 bytes and so below 8 MiB
- **THEN** startup fails, reported under the `memory` key
