# Spec Delta

## MODIFIED Requirements

### Requirement: The JSON codec

The standard JSON codec SHALL claim `application/json`, write `application/json; charset=utf-8` at order 100, take any value, honour a type's own JSON methods, and merge a decoded body into what the target already holds. Decoding SHALL fail with the module's trailing-data error when anything but whitespace follows the value, without repeating the body in the error.

#### Scenario: Merging into a set field
- **WHEN** `{"name":"a"}` is decoded into a struct whose `id` field is already set
- **THEN** the struct holds `name` `a` and keeps its `id`

#### Scenario: A type's own method
- **WHEN** a value implementing `json.Marshaler` is encoded
- **THEN** the output is what its `MarshalJSON` returns

#### Scenario: A second value
- **WHEN** `{"name":"a"}{"name":"b"}` is decoded
- **THEN** decoding fails with the trailing-data error

#### Scenario: A stray byte
- **WHEN** `{"name":"a"} x` is decoded
- **THEN** decoding fails with the trailing-data error

#### Scenario: Trailing whitespace
- **WHEN** `{"name":"a"}` followed by a newline is decoded
- **THEN** decoding succeeds

#### Scenario: A body that fails after its value
- **WHEN** the reader returns an error of its own after `{"name":"a"}`
- **THEN** decoding fails with that error, not the trailing-data error

### Requirement: Codecs take their place from their order

A codec SHALL take its place in a chain from the order it declares, 0 when it declares none, lowest first. Wrapping a codec with an explicit order SHALL replace the order it declares, and wrapping an already wrapped codec SHALL replace the order, not nest it. Unwrapping SHALL give back the codec a wrapper holds, and a codec that isn't wrapped as itself.

#### Scenario: An undeclared order comes first
- **WHEN** a chain is built from the standard JSON codec and a codec claiming `application/json` that declares no order, both able to decode a target
- **THEN** the codec without an order decodes it

#### Scenario: Reordering a codec
- **WHEN** the standard JSON codec is wrapped at order -1 and a chain is built from it and a codec claiming `application/json` that declares no order
- **THEN** the standard JSON codec decodes a target both can take

#### Scenario: Rewrapping
- **WHEN** a codec wrapped at order 5 is wrapped again at order 7
- **THEN** it takes order 7, and unwrapping once gives the original codec

#### Scenario: Unwrapping a plain codec
- **WHEN** a codec that was never wrapped is unwrapped
- **THEN** the result is the codec itself
