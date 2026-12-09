# Design

## Context

`broadcast/framepb/frame.proto` sits at the buf module root, so `buf generate` compiles it with the path `frame.proto`, and `frame.pb.go` registers that path with `protoregistry.GlobalFiles`. `RegisterFile` returns an error for a path already registered, and the generated init panics on it unless the `GOLANG_PROTOBUF_REGISTRATION_CONFLICT` environment variable says otherwise (google.golang.org/protobuf v1.36, `reflect/protoregistry/registry.go`). queue's frame (add-queue Decision 8) lives at `framepb/saifmahmud/pkg/queue/v1/frame.proto`, generated with `buf.gen.yaml`'s `opt: module=go.saifmahmud.name/pkg/queue/framepb`, so the Go file still lands in `framepb/`.

## Goals / Non-Goals

**Goals:** broadcast's frame registers under a path no one else will use; nothing on the wire changes.

**Non-Goals:** renaming the proto package or message; a v2 frame.

## Decisions

### 1. Copy queue's layout

The source moves to `broadcast/framepb/saifmahmud/pkg/broadcast/v1/frame.proto` (its header comment and `framepb.go`'s doc, which say "generated from frame.proto", updated to match), the buf module root stays `framepb/`, and `buf.gen.yaml` switches from `paths=source_relative` to `module=go.saifmahmud.name/pkg/broadcast/framepb`, so `frame.pb.go` stays in `framepb/` and the Go import path is unchanged. The `buf:lint:ignore PACKAGE_DIRECTORY_MATCH` comment goes, since the directory now matches the proto package. One layout for both modules beats inventing a second.

A file name prefix (`broadcast_frame.proto`) was rejected: it's unique only by convention, while the package-shaped path follows protobuf's own guidance.

The generated descriptor variable is renamed with the path (`File_frame_proto` to `File_saifmahmud_pkg_broadcast_v1_frame_proto`), a removed export, so broadcast takes a minor bump, 0.2.0, and the pull request title carries `!`. A hand-written alias keeping the old name was rejected: it would keep a symbol named after the path this change abandons.

### 2. Wire compatibility

The registered path isn't part of the encoding: a frame's bytes depend only on field numbers and types. So a replica on 0.1.1 and one on 0.2.0 read each other's frames. `buf breaking` with the FILE rule would report the move as a deleted file; CI doesn't run buf breaking today (add-broadcast's open question), and this move is the reason the rule would fire, so nothing changes there.

### 3. The test

The fixture follows `http/httpvalidation/protobuf`'s pattern: `broadcast/testdata/frame.proto` (so its registered path is `frame.proto`), proto package `broadcastfixture.v1` (its own, so only the path could clash), `go_package` `go.saifmahmud.name/pkg/broadcast;broadcast_test`, with a minimal `buf.yaml` and `buf.gen.yaml` in `testdata/`; the directive `//go:generate sh -c "cd testdata && buf generate && mv gen/frame.pb.go ../fixture_frame_test.go && rm -r gen"` sits in `broadcast/helpers_test.go`, outside `testdata/`, so `make check-generated` runs it. The test, in `broadcast/frame_test.go`, uses the fixture's message and `framepb.Frame` together and asserts the frame's descriptor path is `saifmahmud/pkg/broadcast/v1/frame.proto`. Without the fix, the test binary panics at init, so the test fails by crashing, which is how the bug shows in production too.

### 4. Wire test

A frame with every field set, marshalled with `proto.MarshalOptions{Deterministic: true}` by the current (0.1.1) code, is committed as a hex fixture; the test unmarshals it with the new code and compares with `proto.Equal`, not bytes, since map order isn't part of the contract. It guards against a later field-number edit.

## Risks / Trade-offs

- [A tool that looked up the descriptor by its old path] → none in the repo; `protoregistry` lookups go by full message name, which doesn't change.

## Migration Plan

One pull request: broadcast 0.2.0, titled `fix(broadcast)!: ...`. Apps pick it up with `go get go.saifmahmud.name/pkg/broadcast@v0.2.0`; the connectors' requirements needn't move.

## Docs rollup at archive

Decision 1's rule, that a module's generated proto lives at a package-shaped path (`saifmahmud/pkg/<module>/v1/...`) and why, goes into `docs/broadcast.md` (with a pointer from `docs/queue.md`), so add-queue's Decision 8 and this change share one written rule.

## Review fixes

Round 1 (final, nits only), 2026-12-09:

1. `.gitattributes` marks `broadcast/fixture_frame_test.go` as generated, beside the other generated test fixtures.
2. The fixture's header says why it exists (to link broadcast's frame beside a file at `frame.proto`) instead of narrating history; regenerated.
3. The wire test decodes the 0.1.1 fixture through the core's `unframe`, the path a receiving replica takes, via an `Unframe` helper in `export_test.go` that `RoundTrip` now reuses, and compares the fields.
4. The spec's frame requirement binds readability to the frame's proto package version (`saifmahmud.pkg.broadcast.v1`) rather than the module's major version, since every 0.x release shares major 0; the rolling-deploy scenario and the proposal say the same. Decision 2 didn't say "major", so it's unchanged.

## Outcome

Shipped in one pull request as broadcast 0.2.0. The frame lives at `saifmahmud/pkg/broadcast/v1/frame.proto`; against the old layout the new linking test's binary panicked at start-up with `proto: file "frame.proto" is already registered`, and gorelease reported the descriptor variable's rename as the only API change. Deviation from the reviewed proposal: the spec's compatibility promise is bound to the frame's proto package version rather than the module's major version (review fix 4). Docs rollup done: `docs/broadcast.md` gained the package-shaped path rule, with a pointer from `docs/queue.md`. No open follow-ups.
