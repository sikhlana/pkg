# Tasks

## 1. httpbroadcast reads its peers' answers when the context has ended

- [x] 1.1 Add tests in `http/httpbroadcast/publisher_test.go` for the scenarios of "A broadcast cut short keeps its peers' answers", using peers whose `release` channel holds their answer:
  - one peer accepts and one hangs to the deadline: nil, one `timeout` failure, one log line. Give it a deadline of about a second, since the accepting peer has to answer within it while tests run in parallel under `-race`;
  - every peer hangs to the deadline: an error matching `context.DeadlineExceeded` that names each, all counted. Rewrite `TestPublishReturnsWhenItsContextEnds` into this one;
  - cancelled with one peer accepted: nil, nothing counted or logged. Cancel when a `RoundTripper` around the test network's transport reports that peer's response, per design.md Decision 4, not on the peer's request count;
  - cancelled with none accepted: an error matching `context.Canceled` that names each peer, nothing counted or logged;
  - only the sender's own address resolves, and its server hangs to the deadline: nil.

  Also cover a peer that refuses while another hangs to the deadline, counted as `refused` and `timeout`. Verify each fails on the current code, and that the cancellation cases pass 50 times in a row under `-race` once 1.2 is done.
- [x] 1.2 Judge the results whether or not the context has ended, per design.md Decisions 1 and 2, and update the godoc of `Publish` and `outcome`. Verify the tests from 1.1 and the module's other tests pass, the others unedited.
- [x] 1.3 Update "How a broadcast travels" in `http/httpbroadcast/README.md`: its sentence saying posts cut short by the broadcast's own context are neither logged nor counted now holds for a cancelled broadcast only, a peer that hasn't answered by the deadline is counted as `timeout`, and a broadcast another peer accepted succeeds even when its deadline passes. Add an "Upgrading to 0.4.1" note beside the 0.4.0 one, saying that peers which miss a broadcast's deadline are now counted on `broadcast.http.peer.failures` and logged, so an alert on it may start firing for peers that already hung, that such a broadcast returns nil when another peer accepted it, and to upgrade `broadcast` to 0.5.2 with it. Verify `make check-readmes` passes.
- [x] 1.4 Bump `http/httpbroadcast/VERSION` to 0.4.1 (patch: a fix).
- [x] 1.5 Run the verification chain on `http/httpbroadcast`: `make -C http/httpbroadcast fix`, `lint`, `test`, then `vulncheck`. Verify each exits 0 and that `go.mod` and `go.sum` haven't changed.

## 2. broadcast bounds each heartbeat's send

- [x] 2.1 Add tests in `broadcast/heartbeat_test.go` for the scenarios of "A heartbeat that can't be sent is abandoned", in a `testing/synctest` bubble at the default settings, over a backend wrapping `hub`'s whose sends can be told to hang until their context ends, before or after delivering:
  - sends hang for two minutes: one "broadcast heartbeats missed" warning, and `broadcast.heartbeat.missed` counted once for each interval past the timeout;
  - sends then work again: `HeartbeatCheck` passes within an interval;
  - each heartbeat is delivered and then its send hangs: `HeartbeatCheck` passes at every interval for two minutes, with no warning and nothing counted.

  Verify all three fail on the current code.
- [x] 2.2 Send each heartbeat on a context that ends after the heartbeat interval, per design.md Decision 3. Update the godoc of `beat`, of `Settings.HeartbeatInterval`, of `Settings.HeartbeatTimeout`, which says that at two intervals or less one abandoned heartbeat can count as an outage, and of `Publisher.Publish`, whose reason for returning when its context ends now includes heartbeats. Verify the tests from 2.1 and the module's other tests pass, the others unedited.
- [x] 2.3 Update `broadcast/README.md`: the `HeartbeatInterval` rows say each send gets that long, the `HeartbeatTimeout` rows say what a timeout of two intervals or less means, the `Publisher.Publish` row gives the same reason as its godoc, "Checks" says a heartbeat not sent within an interval is abandoned, and an "Upgrading to 0.5.2" note says to upgrade `httpbroadcast` to 0.4.1 with it, and why. Leave the overview paragraph alone, since `cmd/pkg` bakes it in. Verify `make check-readmes` and `make check-generated` pass.
- [x] 2.4 Bump `broadcast/VERSION` to 0.5.2 (patch: a fix).
- [x] 2.5 Run the verification chain on `broadcast`: `make -C broadcast fix`, `lint`, `test`, then `vulncheck`. Verify each exits 0 and that `go.mod` and `go.sum` haven't changed.

## 3. Every module

- [x] 3.1 Run `make sweep` from the root, which also runs `httpbroadcast`, `redisbroadcast`, `cachetiered` and `broadcasttest` against the changed `broadcast`; it's the one place the two fixes run together. If it fails, fix and repeat 1.5, 2.5 and 3.1 until it passes.

## 4. Review fixes, round 1

- [x] 4.1 Add tests in `http/httpbroadcast/publisher_test.go` for a peer that fails for a reason of its own before the deadline, holding its failure in the `RoundTripper` until the deadline passes: a 503 is counted as `unavailable` and a refused connection as `dial_failed`, with that reason in the log line and in the error, which still wraps only the context's. Verify both fail on the code before 4.2. Also cover a retry that hangs to the deadline after a 503, counted as `timeout`, and a broadcast cancelled after a 503, which counts and logs nobody. Verify all of them pass 50 times in a row under `-race` once 4.2 is done.
- [x] 4.2 Return the last attempt's failure from `send` when the context ends before the next attempt, per the review record in design.md, and update its godoc and the README's `error.type` list.
- [x] 4.3 Repeat 1.5, `make check-readmes`, `make check-generated` and 3.1.
