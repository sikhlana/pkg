# Spec Delta

## ADDED Requirements

### Requirement: A problem body decodes back into a problem
Decoding a problem body SHALL replace every member of the problem: the defined members (type, code, title, status, detail, instance) by name, and every other member into the extensions, decoded as encoding/json decodes into `any` (numbers as float64), or none when there are none. A problem whose extensions use no defined member's name and hold values as encoding/json decodes them SHALL decode to the same members once encoded, except that an empty type comes back as about:blank.

#### Scenario: Round trip
- **GIVEN** a problem with type, code, title, status 409, detail, instance and an extension member `site` holding an object
- **WHEN** it's encoded and the bytes are decoded
- **THEN** the decoded problem has the same defined members, and `site` in its extensions with the same JSON value

#### Scenario: Missing members
- **WHEN** a body holding only title and status is decoded into a problem that already has a code and an extension
- **THEN** the type is about:blank, the other defined members are empty, and the extensions are nil

### Requirement: Only a JSON object or null decodes as a problem
A null body SHALL leave the problem unchanged. A body that isn't a JSON object or null SHALL fail to decode, with an error naming the problem type, and leave the problem unchanged.

#### Scenario: Not an object
- **WHEN** a body is a JSON array, string, number or boolean
- **THEN** decoding fails with a type error naming the problem type, and the problem is unchanged

#### Scenario: Null error field
- **GIVEN** a struct with a non-pointer problem field `error` that already holds a code and a status
- **WHEN** a body whose `error` is `null` is decoded into it
- **THEN** decoding succeeds and the field is left as it was

### Requirement: Defined members decode as RFC 9457 asks
When decoding, a defined member that's JSON null SHALL count as absent, and a defined member of the wrong JSON type SHALL be ignored, leaving its field empty, while every other member still decodes. An absent, empty, null or ignored type SHALL decode as about:blank.

#### Scenario: Wrong type
- **WHEN** a body holds a type, a title, an extension member `balance` and a status that's the string `"403"`
- **THEN** decoding succeeds, the status is ignored and left at 0, and the type, title and `balance` decode

#### Scenario: Absent type
- **WHEN** a body has no type member, or a type that's empty, `null` or a number
- **THEN** the decoded type is about:blank

#### Scenario: Integral status with a fraction or exponent
- **WHEN** a body's status is `409.0` or `4.09e2`
- **THEN** the decoded status is 409, while a status of `409.5` is ignored and left at 0
