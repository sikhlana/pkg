# Spec Delta

## ADDED Requirements

### Requirement: The frame size limit is a size

The subscribe half's `body_limit` SHALL take a size, as text with an SI or IEC unit, such as `2MiB` or `2MB`, or as a
number of bytes, as configsize decodes it, and SHALL bound the frames the server accepts.

#### Scenario: A frame size limit with a unit

- **GIVEN** a subscription whose `subscribe.body_limit` is `1KiB`
- **WHEN** an authenticated peer posts a frame whose body is larger than 1024 bytes
- **THEN** the server answers 413
