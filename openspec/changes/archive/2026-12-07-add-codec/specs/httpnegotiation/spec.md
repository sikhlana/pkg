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

## MODIFIED Requirements

### Requirement: Equal orders on an overlapping claim fail startup

Building a negotiator from two codecs with equal order whose claims overlap, through the same media type or a `type/*` range covering the other's, SHALL fail with an error matching `ErrDuplicateMediaType` that names the media type and both codecs. Codecs with equal order and no overlapping claim SHALL be ordered by the media type they write, or by their first claimed media type when they write none, then by their first claimed media type, so the order never depends on registration.

#### Scenario: Two JSON codecs at one order
- **WHEN** an app plugs in two codecs that both claim `application/json` and both declare order 5
- **THEN** startup fails with `ErrDuplicateMediaType`, naming `application/json` and both codecs

#### Scenario: A wildcard and an exact claim at one order
- **WHEN** an app plugs in a codec claiming `text/csv` at the text codec's order
- **THEN** startup fails with `ErrDuplicateMediaType`, naming `text/csv` and both codecs

#### Scenario: Two codecs writing one type
- **WHEN** an app plugs in two codecs at one order that both write `application/json` and claim disjoint types, in either registration order
- **THEN** both orders answer an open Accept with the same codec
