## ADDED Requirements

### Requirement: The API comparison is bounded in memory and time

CI SHALL stop a module's API comparison once it uses more than its memory cap, 2 GiB unless the check is told otherwise, or runs longer than its time limit. A stopped comparison SHALL fail the check for that module as a problem in the pull request's check summary and annotations, naming the bound it exceeded and its known causes, and SHALL NOT stop the other changed modules from being checked and reported.

#### Scenario: Comparison exceeds the memory cap
- **WHEN** `logger`'s API comparison against its last release grows past 2 GiB, as one does for a generic method returning its own type instantiated with the method's type parameter
- **THEN** the comparison is stopped within a fraction of a second's growth past the cap, and the check fails for `logger` with a problem naming the 2 GiB cap and cycles of generic methods

#### Scenario: Other modules still checked
- **WHEN** a pull request changes `logger`, whose comparison exceeds the memory cap, and `kernel`, whose comparison passes
- **THEN** the check summary shows `kernel` passing and `logger` failing with its problem, and the check fails overall

#### Scenario: Comparison exceeds the time limit
- **WHEN** `logger`'s API comparison runs past its time limit, for example while a base version's download stalls
- **THEN** it is stopped, and the check fails for `logger` with a problem naming the time limit

#### Scenario: Cap set for one run
- **WHEN** the check runs with a memory cap of 512 MiB and a module's comparison peaks at 330 MiB
- **THEN** that module's comparison completes and is judged as usual

#### Scenario: Cap below one MiB refused
- **WHEN** the check is told to use a memory cap of 0 or a negative number of MiB
- **THEN** it fails before checking any module, naming the flag

#### Scenario: Ordinary comparison under the default cap
- **WHEN** a module's comparison peaks at 330 MiB
- **THEN** it completes and is judged as usual, with no bound mentioned

### Requirement: A memory-cap failure names its remedy

A module's API comparison stopped by the memory cap SHALL fail with a problem that names the remedy: avoiding a cycle of generic methods, such as a generic method returning its own type instantiated with the method's type parameter, until the comparison tool handles it.

#### Scenario: Remedy named
- **WHEN** `logger`'s comparison is stopped by the memory cap
- **THEN** its problem tells the author to avoid a cycle of generic methods, giving that shape as the example
