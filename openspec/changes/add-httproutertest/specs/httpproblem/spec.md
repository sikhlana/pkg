# Spec Delta

## ADDED Requirements

### Requirement: A problem body decodes back into a problem
Decoding a problem body SHALL replace every member of the problem it decodes into: the defined members (type, code, title, status, detail and instance) from their names, and every other member into the extensions, decoded as encoding/json decodes into `any` (numbers as float64), or no extensions at all when there are none. A problem encoded then decoded SHALL have the same members. A body that isn't a JSON object, or a defined member of the wrong JSON type, SHALL fail to decode.

#### Scenario: Round trip
- **GIVEN** a problem with type, code, title, status 409, detail, instance and an extension member `site` holding an object
- **WHEN** it's encoded and the bytes are decoded
- **THEN** the decoded problem has the same defined members, and `site` in its extensions with the same JSON value

#### Scenario: Missing members
- **WHEN** a body holding only title and status is decoded into a problem that already has a code and an extension
- **THEN** the other defined members are empty, and the extensions are nil

#### Scenario: Wrong type
- **WHEN** a body's status is the string `"409"`
- **THEN** decoding fails
