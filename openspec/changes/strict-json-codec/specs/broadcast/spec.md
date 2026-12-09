# Spec Delta

## MODIFIED Requirements

### Requirement: Codecs must be able to read what they write

Building the broadcast codec chain SHALL fail startup when a codec writes a media type that no codec in the chain claims, since no replica could decode its messages. The failure SHALL name the codec's own type, not a wrapper the app placed it in to set its order.

#### Scenario: A codec writing an unclaimed type
- **WHEN** the app adds a codec that claims `application/vnd.acme+json` but writes `application/json-seq`
- **THEN** startup fails naming the codec and the media type

#### Scenario: An ordered codec writing an unclaimed type
- **WHEN** an app adds, at order 5, a codec of type `acme.CSV` that writes `text/csv`, which no codec claims
- **THEN** startup fails naming `acme.CSV`
