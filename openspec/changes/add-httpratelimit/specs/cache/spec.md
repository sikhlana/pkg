# Spec Delta

## ADDED Requirements

### Requirement: Update changes a value atomically

Updating a key SHALL hand the caller's function the key's current value, the lifetime it has left and whether it
holds one, and SHALL store the value and lifetime the function returns only if the key is unchanged since it was read,
reading again and calling the function again when a concurrent write won. After repeated losses it SHALL fail with
`ErrContended`, storing nothing. A function declining to write SHALL leave the key untouched.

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

### Requirement: Update reads beneath a layer

On a layered instance, updating SHALL read the value and lifetime from the instance beneath, so a copy the layer keeps
for less time never shortens what the function sees, and SHALL still write through the layer.

#### Scenario: A layered instance's copy doesn't shorten the lifetime

- **GIVEN** a layered instance whose layer caps its copies at 1 second, over a key stored for 10 seconds and read
  through the layer
- **WHEN** the key is updated through the layer
- **THEN** the function sees about 10 seconds left
