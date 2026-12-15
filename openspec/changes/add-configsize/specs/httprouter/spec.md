# Spec Delta

## ADDED Requirements

### Requirement: The body limit is a size

A router's `body_limit` SHALL take a size, as text with an SI or IEC unit, such as `2MiB` or `2MB`, or as a number of
bytes, as configsize decodes it.

#### Scenario: A body limit with a unit

- **GIVEN** a router loaded from a config setting `body_limit: 2KiB`
- **WHEN** a client posts a body of 2048 bytes, and then one of 2049 bytes
- **THEN** the first reaches the handler, and the second is rejected with a 413
