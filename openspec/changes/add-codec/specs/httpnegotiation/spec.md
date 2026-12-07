# Spec Delta

## ADDED Requirements

### Requirement: Codecs are the codec module's

httpnegotiation's codec interfaces, its JSON codec and its protobuf and protojson codecs SHALL be the codec module's, so a codec written against either package plugs in through either. Its chain-building sentinels and the protobuf codecs' not-a-message sentinel SHALL be the codec module's values, so `errors.Is` matches either name, and wrapping a codec with an order through either package SHALL give the same result.

#### Scenario: A codec written against the codec module
- **WHEN** an app plugs a codec implementing the codec module's interface into the codec group
- **THEN** a negotiator built from the codec group binds and answers through it

#### Scenario: A duplicate claim matched by either name
- **WHEN** an app plugs in two codecs that both claim `application/json` at order 5
- **THEN** startup fails with an error matching httpnegotiation's `ErrDuplicateMediaType` and the codec module's alike

#### Scenario: The protobuf codec by either name
- **WHEN** a negotiator is built from the codec module's protobuf codec, and a request with `Accept: application/x-protobuf` is answered with a proto message
- **THEN** the response is `application/x-protobuf`, as with httpnegotiation's protobuf codec
