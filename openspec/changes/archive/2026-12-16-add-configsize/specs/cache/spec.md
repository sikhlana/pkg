# Spec Delta

## MODIFIED Requirements

### Requirement: The memory store keeps values within a byte budget

An instance named `memory` SHALL always be registered, with the default byte budget, and each entry of the `memory`
section SHALL be a further memory instance with the budget its `max_size` sets, a size as configsize decodes it. Each
SHALL keep values in the process's memory within its budget, evicting values when the budget is full, and SHALL run
nothing in the background. A negative budget SHALL fail startup when the instance opens, reported under its section.

#### Scenario: A full budget evicts

- **WHEN** a memory instance's budget is 1 KiB and 100 values of 100 bytes are stored
- **THEN** fewer than 100 remain and each that remains reads back intact

#### Scenario: A budget written with a unit

- **WHEN** the `memory` section declares an instance whose `max_size` is `1KiB`, and 100 values of 100 bytes are stored
  through the cache over it
- **THEN** fewer than 100 remain and each that remains reads back intact

#### Scenario: The built-in memory instance needs no section

- **WHEN** `default` is `memory` and the `memory` section is empty
- **THEN** the default cache keeps values in the process within the default budget
