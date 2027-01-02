# configvalidator Specification Delta

## ADDED Requirements

### Requirement: A part's problems can be put under the key that holds it

A caller that checks a part of a config on its own SHALL be able to put what it found under the key the part sits at, given as its
segments. Each violation SHALL be reported under that key followed by its own, and still match what it matched before. An error
that names no key SHALL be reported whole under the key given. No error SHALL stay none.

#### Scenario: Violations found in a section

- **GIVEN** a section whose check reports `client.addrs` and `key_prefix`
- **WHEN** its problems are put under `lock` and `redis`
- **THEN** they're reported as `lock.redis.client.addrs` and `lock.redis.key_prefix`

#### Scenario: A sentinel with no key

- **WHEN** a module's own sentinel is put under `queue`, `main` and `amqp`
- **THEN** it's reported under `queue.main.amqp`, and still matches the sentinel

#### Scenario: Nothing wrong

- **WHEN** a section with no problem is put under a key
- **THEN** there's no error
