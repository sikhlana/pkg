# Spec Delta

## MODIFIED Requirements

### Requirement: Stores are registered by name and selected by mode

The operator's `mode` SHALL select exactly one registered store. An unset or unknown mode, two stores
under one name, or an invalid name SHALL fail startup, naming the registered stores. The selected store SHALL
open when the app starts and close when it stops. A store that layers over another SHALL have the store beneath
it opened first; an unknown store beneath, or one that is itself layered, SHALL fail startup.

#### Scenario: An unknown mode fails startup

- **WHEN** `mode` names no registered store
- **THEN** startup fails, naming the registered stores

#### Scenario: A layer over a layer fails startup

- **WHEN** the selected store layers over a store that is itself layered
- **THEN** startup fails with `ErrLayeredUnder`

### Requirement: The memory store keeps values within a byte budget

A store named `memory` SHALL always be registered. It SHALL keep values in the process's memory within a byte
budget the operator may set, evicting values when the budget is full, and SHALL run nothing in the background.

#### Scenario: A full budget evicts

- **WHEN** the memory store's budget is 1 KiB and 100 values of 100 bytes are stored
- **THEN** fewer than 100 remain and each that remains reads back intact

### Requirement: The discard store keeps nothing

A store named `discard` SHALL always be registered. Every read SHALL miss, every write and removal SHALL succeed
without keeping anything, and adding and incrementing-or-adding SHALL report success.

#### Scenario: A stored value is never read back

- **WHEN** `mode` is `discard` and a value is stored and read back
- **THEN** the read reports it missing
