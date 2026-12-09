# Spec Delta

## MODIFIED Requirements

### Requirement: JSON and protobuf payloads decode without extra wiring

A handler SHALL receive its typed value from a body encoded as protobuf binary, protobuf JSON or plain JSON, chosen by the message's content type and the handler's type, without any codec registration. A proto message SHALL be sent as protobuf binary and any other value as JSON. Further codecs MAY be added.

#### Scenario: JSON into a proto message
- **WHEN** a producer outside this module sends a JSON body with content type `application/json` to a queue whose handler takes a proto message
- **THEN** the handler receives the message decoded from protobuf JSON

#### Scenario: JSON into a struct
- **WHEN** a JSON body arrives for a handler that takes a plain struct
- **THEN** the handler receives the struct

#### Scenario: A body with trailing data
- **WHEN** an `application/json` body holds a second value after the first, decoded by the standard JSON or protojson codec
- **THEN** the handler isn't called and the message is dead-lettered

#### Scenario: A streaming third-party JSON codec
- **WHEN** the app adds a codec for `application/vnd.acme+json` that decodes one value from a stream, and a body of that type holds a second value after the first
- **THEN** the handler receives the first value

## ADDED Requirements

### Requirement: Codecs must be able to read what they write

Building the queue codec chain SHALL fail startup when a codec writes a media type that no codec in the chain claims, since no consumer could decode its messages. The failure SHALL name the codec's own type, not a wrapper the app placed it in to set its order.

#### Scenario: A codec writing an unclaimed type
- **WHEN** the app adds a codec that claims `application/vnd.acme+json` but writes `application/json-seq`
- **THEN** startup fails naming the codec and the media type

#### Scenario: An ordered codec writing an unclaimed type
- **WHEN** an app adds, at order 5, a codec of type `acme.CSV` that writes `text/csv`, which no codec claims
- **THEN** startup fails naming `acme.CSV`
