# Spec Delta

## MODIFIED Requirements

### Requirement: Registered as the redis backend

The module SHALL register a broadcast backend named `redis`, for broadcast's `mode` to select among the backends the app registers, configured from the `redis` section of broadcast's config, whose one `client` setting both halves connect with, at redisclient's default developer settings, so publishing and subscribing always reach the same Redis.

#### Scenario: Selected
- **WHEN** the module is listed and `mode` is `redis`
- **THEN** broadcasts travel over Redis

#### Scenario: Not selected
- **WHEN** the module is listed and `mode` is another backend's
- **THEN** no Redis client is built and no file is read

#### Scenario: The only backend
- **WHEN** the module is listed, no other broadcast backend is registered, and `mode` is unset
- **THEN** broadcasts travel over Redis

#### Scenario: The client runs at redisclient's defaults
- **WHEN** a half opens
- **THEN** its client uses redisclient's default timeouts and connection lifetimes, which the `redis.client` section holds no key for
