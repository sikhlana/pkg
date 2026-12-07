# faults Specification

## Purpose

Gives every store's faults one shared classification, a category saying whether and how a failed call can be retried, and one sentinel for each failure several stores share, so a caller can classify and match an error from any store without importing that store's module.

## Requirements

### Requirement: Categories carry retry semantics

Every category SHALL report whether the same call may succeed later: contention, capacity, unavailable and timeout SHALL be transient, and constraint, input, missing, denied and unknown SHALL NOT be. Every category SHALL have a lower-case name for logs.

#### Scenario: A transient category
- **WHEN** a caller asks whether the contention category is transient
- **THEN** it is, and its name is `contention`

#### Scenario: A permanent category
- **WHEN** a caller asks whether the constraint category is transient
- **THEN** it isn't

#### Scenario: The zero category
- **WHEN** a caller asks whether an unset category is transient
- **THEN** it isn't, and its name is `unknown`

### Requirement: Failures several stores share match one sentinel

A failure that two or more stores report SHALL match the same shared sentinel whichever store reported it, so a caller can match it without importing any store's module.

#### Scenario: A duplicate in either database
- **WHEN** a Postgres unique violation and a MySQL duplicate entry are each translated by their store's module
- **THEN** both faults match the shared unique violation sentinel

#### Scenario: A lock that couldn't be taken in either database
- **WHEN** a Postgres lock timeout (SQLSTATE 55P03) and a MySQL lock wait timeout (error 1205) are each translated by their store's module
- **THEN** both faults match the shared lock not available sentinel, and their codes tell the stores apart

#### Scenario: No rows in either database
- **WHEN** a Postgres and a MySQL query each find no rows and the errors are translated
- **THEN** both faults match the shared no rows sentinel, in the missing category

### Requirement: A category is found anywhere in an error chain

Looking up an error's category SHALL return the category of the outermost error in its chain that carries one, and SHALL report none when no error in the chain carries one.

#### Scenario: A wrapped fault
- **WHEN** an error carrying the contention category is wrapped with further context and its category is looked up
- **THEN** the lookup returns contention

#### Scenario: An ordinary error
- **WHEN** the category of an error that no store module produced is looked up
- **THEN** the lookup reports none

### Requirement: A code is found anywhere in an error chain

Looking up an error's code SHALL return the fault's code (the store's raw code, or a fixed name for a client-side failure) from the outermost error in its chain that carries one, and SHALL report none when no error in the chain carries one.

#### Scenario: A wrapped fault's code
- **WHEN** an error carrying code `23505` is wrapped with further context and its code is looked up
- **THEN** the lookup returns `23505`
