## RENAMED Requirements

- FROM: `### Requirement: The operator tunes the cost`
- TO: `### Requirement: The operator and the developer tune the cost`

## MODIFIED Requirements

### Requirement: Passwords are hashed with argon2id

Hashing a password SHALL produce an argon2id PHC string carrying the algorithm, version, memory, iterations,
parallelism, a random salt and the key, so hashing one password twice gives different strings, and SHALL use the
configured parameters: the memory from the operator's config and the iterations and parallelism from the developer's
settings.

#### Scenario: Two hashes of one password differ

- **WHEN** the same password is hashed twice
- **THEN** both are argon2id PHC strings with the configured parameters, and they differ

### Requirement: Verifying reports whether a password matches

Verifying a password against a hash SHALL report whether it matches, comparing in constant time and using the
parameters the hash carries rather than the configured ones. A wrong password SHALL be a non-match, not an error; a
string that isn't a well-formed argon2id PHC hash of the supported version SHALL fail with `ErrInvalidHash`.

#### Scenario: The right password

- **WHEN** a password is verified against its own hash
- **THEN** it matches

#### Scenario: A wrong password

- **WHEN** another password is verified against the hash
- **THEN** it doesn't match, and no error is returned

#### Scenario: A hash under older parameters

- **GIVEN** a hash made with 32 MiB of memory and 2 iterations
- **WHEN** the memory and iterations are raised and the password is verified
- **THEN** it matches

#### Scenario: Not an argon2id hash

- **WHEN** a password is verified against a bcrypt hash or an arbitrary string
- **THEN** verification fails with `ErrInvalidHash`

### Requirement: A hash under other parameters needs rehashing

Verifying a matching password SHALL report that its hash needs rehashing when the hash's memory, iterations or
parallelism differ from the configured ones, or its salt isn't 16 bytes or its key 32, and not otherwise; a password
that doesn't match SHALL never be reported as needing rehashing. A caller rehashes on sign-in, so a change of parameters
spreads without resets.

#### Scenario: Raised parameters

- **GIVEN** a hash made with 2 iterations and the developer's settings now giving 3
- **WHEN** the right password is verified
- **THEN** it matches and needs rehashing

#### Scenario: A short salt

- **GIVEN** a hash with an 8-byte salt made with the configured parameters
- **WHEN** the right password is verified
- **THEN** it matches and needs rehashing

#### Scenario: Current parameters

- **WHEN** the right password is verified against a hash made with the configured parameters
- **THEN** it matches and doesn't need rehashing

### Requirement: The operator and the developer tune the cost

The memory SHALL come from operator config, and the iterations and parallelism from the developer's settings, which
operator config SHALL NOT hold; each unset value means its default: 64 MiB, 3 iterations and 4 lanes. Memory below
8 MiB or above 1 GiB, or a negative memory or `max_concurrent`, SHALL fail startup, reported under its key; iterations
above 16, parallelism above 255, or a negative value of either SHALL fail building the hasher, naming its field path,
such as `Settings.Parallelism`.

#### Scenario: Defaults

- **WHEN** the config sets no memory and the app gives no settings
- **THEN** hashes carry 64 MiB of memory, 3 iterations and 4 lanes

#### Scenario: Too little memory

- **WHEN** the config sets memory to 1 MiB
- **THEN** startup fails, reported under the memory key

#### Scenario: Too many lanes

- **WHEN** the developer's settings give parallelism 300
- **THEN** building the hasher fails with an error naming `Settings.Parallelism`

#### Scenario: A negative concurrency cap

- **WHEN** the config sets `max_concurrent` to -1
- **THEN** startup fails, reported under the `max_concurrent` key

#### Scenario: Settings given

- **WHEN** the app gives settings of 2 iterations and 1 lane
- **THEN** hashes carry 2 iterations and 1 lane, with the configured memory

#### Scenario: Iterations aren't operator config

- **WHEN** an operator's config file sets `iterations` beside `memory`
- **THEN** loading the file fails, naming the unknown key
