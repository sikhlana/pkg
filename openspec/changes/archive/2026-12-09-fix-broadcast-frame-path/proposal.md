# Proposal

## Why

broadcast's generated frame registers itself in protobuf-go's global registry under the bare path `frame.proto`. protobuf-go panics at package initialisation when two linked files share a path, so any binary that imports `broadcast` and links another file at `frame.proto` (a service's own frame, or a library's) crashes before `main` runs. The add-queue review found it; queue avoided it by placing its frame at `saifmahmud/pkg/queue/v1/frame.proto`.

## What Changes

- broadcast's frame moves to the proto path `saifmahmud/pkg/broadcast/v1/frame.proto`, so the path it registers under is its own. The proto package, message name, field numbers and Go package `broadcast/framepb` stay as they are, so frames on the wire don't change and replicas on the old and new versions keep exchanging messages during a rolling deploy.
- A test links broadcast's frame beside another generated file whose path is `frame.proto` and checks the binary initialises. The pairing with queue's frame is already covered by queue's `TestFrameRegistersBesideBroadcasts`; broadcast's tests can't import queue, which requires broadcast.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `broadcast`: adds a requirement that the module can be linked beside other protobuf files without a registration conflict, and states in the frame requirement that a frame's encoding stays readable across releases until the frame's proto package version changes.

## Impact

- `broadcast`: its exported API changes in one place: protoc-gen-go names the file descriptor variable after the proto path, so `framepb.File_frame_proto` becomes `framepb.File_saifmahmud_pkg_broadcast_v1_frame_proto`. Nothing in the repo uses the old name. A removed export takes a minor bump pre-1.0: 0.1.1 to 0.2.0, with `!` in the pull request title.
- No other module changes. Connectors (`redisbroadcast`, `httpbroadcast`) and `broadcasttest` carry frames as bytes and don't reference the descriptor variable, so they need no bump: an app picks the fix up by requiring broadcast 0.2.0, which minimal version selection accepts for them.
- One pull request.
