# configsize Specification

## Purpose

Lets an operator write a byte size in config as text with an SI or IEC unit, such as `64MiB` or `64MB`, or as a number
of bytes, decoded into one field type that validation still checks as a byte count.

## Requirements

### Requirement: Sizes decode from text with SI and IEC units

A size given as text SHALL decode to its number of bytes: a decimal number followed by an optional unit. `KB`, `MB`,
`GB`, `TB`, `PB` and `EB` SHALL be powers of 1000, and `KiB`, `MiB`, `GiB`, `TiB`, `PiB` and `EiB` powers of 1024.
Units SHALL match ignoring case, the trailing `B` MAY be left out, and a space MAY separate the number from its unit.
A number without a unit SHALL be bytes.

#### Scenario: An IEC unit

- **WHEN** a size is decoded from `64MiB`
- **THEN** it is 67108864 bytes

#### Scenario: An SI unit

- **WHEN** a size is decoded from `64MB`
- **THEN** it is 64000000 bytes

#### Scenario: Short forms, any case, with a space

- **WHEN** a size is decoded from `64Mi`, from `64 mib` and from `64M`
- **THEN** the first two are 67108864 bytes and the third is 64000000 bytes

#### Scenario: No unit

- **WHEN** a size is decoded from `1048576`
- **THEN** it is 1048576 bytes

### Requirement: A fraction rounds down to whole bytes

A size given as text with a fractional number SHALL decode to the whole bytes it covers, rounding down.

#### Scenario: A fractional unit

- **WHEN** a size is decoded from `1.5KiB`
- **THEN** it is 1536 bytes

#### Scenario: A fraction of a byte

- **WHEN** a size is decoded from `2.9`
- **THEN** it is 2 bytes

### Requirement: Text that isn't a size fails

Empty text, text that doesn't parse as a size, that holds a comma, that carries a sign, or whose size exceeds the
largest 64-bit signed integer SHALL fail to decode with an error matching the invalid-size sentinel, and SHALL never
decode to some other size.

#### Scenario: Empty text

- **WHEN** a size is decoded from empty text
- **THEN** it fails with the invalid-size sentinel, rather than decoding as zero

#### Scenario: An unknown unit

- **WHEN** a size is decoded from `16 megabytes`
- **THEN** it fails with the invalid-size sentinel

#### Scenario: A decimal comma

- **WHEN** a size is decoded from `1,5GiB`
- **THEN** it fails with the invalid-size sentinel, rather than decoding as 15 GiB

#### Scenario: A sign

- **WHEN** a size is decoded from `-1MiB` or from `+1MiB`
- **THEN** it fails with the invalid-size sentinel

#### Scenario: Past the largest size

- **WHEN** a size is decoded from `8EiB`, one byte past the largest 64-bit signed integer
- **THEN** it fails with the invalid-size sentinel, while `7EiB` decodes

### Requirement: Sizes load through configloader as text or numbers

A size field loaded through configloader SHALL take a number in a config file as that many bytes, and text from a
config file or the environment as above. A size that fails to decode SHALL fail loading with configloader's
undecodable-value error, which SHALL NOT contain the text.

#### Scenario: A number in a file

- **WHEN** a config file sets a size field to the number 1048576
- **THEN** the field holds 1048576 bytes

#### Scenario: Text in a file

- **WHEN** a config file sets a size field to `2MiB`
- **THEN** the field holds 2097152 bytes

#### Scenario: Text from the environment

- **WHEN** the environment sets a size field's variable to `2MB`
- **THEN** the field holds 2000000 bytes

#### Scenario: Text that isn't a size

- **WHEN** the environment sets a size field's variable to `lots`
- **THEN** loading fails with configloader's undecodable-value error, and the error doesn't contain `lots`

### Requirement: Validation checks a size as bytes

The validate tags on a size field SHALL compare its number of bytes, whatever form the operator wrote it in, and a
violation SHALL be reported under the field's key.

#### Scenario: A bound written in bytes, a value written with a unit

- **GIVEN** a size field tagged `validate:"lte=1048576"`
- **WHEN** a config sets it to `2MiB`, and another config sets it to `1MiB`
- **THEN** the first fails validation under the field's key, and the second passes
