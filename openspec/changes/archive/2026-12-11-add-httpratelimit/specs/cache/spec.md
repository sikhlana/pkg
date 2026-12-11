# Spec Delta

## ADDED Requirements

### Requirement: Update changes a value atomically

Updating a key SHALL hand a function the key's value, remaining lifetime and whether it holds one, and SHALL store
what the function returns only if the key is unchanged since the read, otherwise reading and calling it again, then
failing with `ErrContended`, storing nothing. Declining to write, or removing a missing key, SHALL write nothing.

#### Scenario: Concurrent updates lose nothing

- **WHEN** 50 goroutines each update one key by reading a number and storing it plus one, retrying on `ErrContended`
- **THEN** the key holds 50

#### Scenario: The function sees the remaining lifetime

- **GIVEN** a key stored with a lifetime of 10 seconds, 4 seconds ago
- **WHEN** it's updated
- **THEN** the function sees about 6 seconds left, and the lifetime it returns replaces it

#### Scenario: Declining to write changes nothing

- **WHEN** the function declines to write
- **THEN** the key keeps its value and lifetime, and the update reports nothing written

#### Scenario: Removing a missing key writes nothing

- **GIVEN** a key that holds nothing
- **WHEN** it's updated with a function returning a lifetime of zero
- **THEN** the update reports nothing written

### Requirement: Update reads beneath a layer

On a layered instance, updating SHALL read the value and lifetime from the instance beneath and SHALL still write
through the layer, so a copy the layer keeps, which may be stale, never decides what the function sees.

#### Scenario: A stale copy doesn't decide the update

- **GIVEN** a layered instance whose layer still holds an old value for a key the instance beneath has since changed
- **WHEN** the key is updated through the layer
- **THEN** the function sees the newer value, and its write succeeds

#### Scenario: A copy's lifetime doesn't decide the update

- **GIVEN** a layered instance whose layer reports 1 second left on its copy of a key stored beneath for 10 seconds
- **WHEN** the key is updated through the layer
- **THEN** the function sees about 10 seconds left

### Requirement: A layer reports what the store beneath holds

A layered store SHALL report the keys, values and lifetimes the instance beneath holds, apart from copies it keeps that
are stale until it drops them.

#### Scenario: A layer reads back what's beneath

- **GIVEN** a layered instance over an instance holding a key for 10 seconds, with no write to the key since
- **WHEN** the key is read through the layer
- **THEN** it returns the value beneath, with about 10 seconds left
