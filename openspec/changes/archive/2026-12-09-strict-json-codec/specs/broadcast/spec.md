# Spec Delta

## MODIFIED Requirements

### Requirement: Payloads go through the broadcast codec chain

A broadcast SHALL be encoded by the first codec in the broadcast codec chain that can encode the value, and its frame SHALL carry the media type that codec writes. A receiver SHALL decode each subscriber's copy through the codec its chain finds for that media type and the subscriber's type. The standard JSON codec SHALL always be in the chain; other codecs SHALL join only when the app adds them. A message no codec decodes for a subscriber SHALL be logged and counted as that subscriber's failure.

#### Scenario: A proto message with protobuf added
- **WHEN** the app adds the protobuf codec, and a proto message is broadcast
- **THEN** its frame carries `application/x-protobuf`, and a subscriber typed as that message receives it

#### Scenario: A plain struct
- **WHEN** a struct that isn't a proto message is broadcast
- **THEN** it's encoded as JSON

#### Scenario: Trailing data
- **WHEN** a frame's `application/json` body holds a second value after the first, decoded by the standard JSON or protojson codec
- **THEN** decoding fails for every subscriber, and each failure is counted

#### Scenario: A streaming third-party JSON codec
- **WHEN** the app adds a codec for `application/vnd.acme+json` that decodes one value from a stream, and a frame of that type holds a second value after the first
- **THEN** every subscriber receives the first value

### Requirement: Codecs must be able to read what they write

Building the broadcast codec chain SHALL fail startup when a codec writes a media type that no codec in the chain claims, since no replica could decode its messages. The failure SHALL name the codec's own type, not a wrapper the app placed it in to set its order.

#### Scenario: A codec writing an unclaimed type
- **WHEN** the app adds a codec that claims `application/vnd.acme+json` but writes `application/json-seq`
- **THEN** startup fails naming the codec and the media type

#### Scenario: An ordered codec writing an unclaimed type
- **WHEN** an app adds, at order 5, a codec of type `acme.CSV` that writes `text/csv`, which no codec claims
- **THEN** startup fails naming `acme.CSV`
