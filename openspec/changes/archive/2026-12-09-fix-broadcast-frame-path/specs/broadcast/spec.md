# Spec Delta

## ADDED Requirements

### Requirement: The module links beside other protobuf files

A binary SHALL be able to link the module beside any other generated protobuf file registered at a different path that declares no `saifmahmud.pkg.broadcast.v1` names, including one registered at `frame.proto`, without a registration conflict at initialisation.

#### Scenario: Another frame.proto in the binary
- **WHEN** a binary links the module and another generated protobuf file registered at the path `frame.proto`
- **THEN** the binary initialises and broadcasts as usual

## MODIFIED Requirements

### Requirement: One frame for every connector

Every message SHALL travel as one protobuf frame holding its topic, its sender's origin, its content type, its metadata and its body. The core SHALL frame and unframe messages itself, so a connector carries each frame as opaque bytes beside its topic. A frame that doesn't decode SHALL be dropped and counted. A frame's encoding SHALL stay readable by every release until the frame's proto package version changes.

#### Scenario: A third-party connector
- **WHEN** a connector outside the core carries a frame's bytes unchanged from one replica to another
- **THEN** the receiving replica's subscribers get the same topic, payload and trace context the sender broadcast

#### Scenario: A corrupt frame
- **WHEN** a connector delivers bytes that don't decode as a frame
- **THEN** no subscriber is called, and the frame is counted as dropped

#### Scenario: A rolling deploy
- **WHEN** replicas on two releases sharing the frame's proto package version broadcast to each other
- **THEN** each decodes the other's frames
