# Spec Delta

## MODIFIED Requirements

### Requirement: The redis store is registered for cache's mode

The module SHALL register a cache store named `redis`. Registered but not selected, it SHALL build no client and
read no file.

#### Scenario: Selecting redis

- **WHEN** the app lists the module and sets cache's `mode` to `redis` with a valid `redis` section
- **THEN** values are kept in that Redis
