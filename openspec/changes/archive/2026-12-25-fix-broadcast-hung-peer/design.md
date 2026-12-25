# Design

## Context

- `publisher.Publish` (`http/httpbroadcast/publisher.go`) posts to every peer at once, waits for all of them, then returns `ctx.Err()` when the context has ended, before `outcome` reads the results. The check was there so that heartbeats cancelled as a replica stops don't count against its peers. It also covers deadlines, and throws away the answers that did arrive.
- `Receiver.beat` (`broadcast/heartbeat.go`) sends a heartbeat, waits for the next tick, then checks how old the last heartbeat is. The send runs on the runner's context, which has no deadline, so only the backend's own limits end it: 30 seconds per exchange over HTTP (`httpclient.DefaultTimeout`), and none on a single Redis node, whose client has no read timeout by default and relies on the caller's deadline.
- `HeartbeatCheck` reads the clock itself, so a hung send never made it pass wrongly. It can make it fail wrongly: with one hung HTTP peer, each replica's heartbeats go out about every 30 seconds, and the check fails when the last one to arrive is more than 30 seconds old. Peers' heartbeats count too, so it takes a replica whose only other peer hangs, or healthy replicas that send in step.
- `Publisher.Publish` is documented to return when its context ends, so a deadline is enough to end a send on any backend that follows the contract.

## Goals / Non-Goals

**Goals:** what a broadcast reports matches what its peers did, and heartbeats keep their pace whatever a send does.

**Non-Goals:**

- Returning from `Publish` as soon as one peer accepts. The posts to the others would outlive the call, and `Close` relies on every publish having finished.
- A deadline on the app's own broadcasts. Their context is the caller's.
- A shorter HTTP client timeout. With both fixes nothing in the module depends on it.

## Decisions

### 1. The results are read whether or not the context has ended

`Publish` always calls `outcome`, passing it the context's error as it stood once every post had returned, so a context that ends a moment later can't change the verdict halfway through.

- Another peer accepted, or there's no other peer: nil, as always.
- Otherwise, with the context ended: an error that wraps the context's error and carries each peer's failure as text. Only the context's error is wrapped, so callers matching `context.DeadlineExceeded` keep working, and the `error.type` on broadcast's sent-messages metric, taken from the error's type, doesn't change. Wrapping the peers' errors too would turn that label into the name of a joined error.
- Otherwise: the peers' errors joined, as today.

A replica on its own whose post to itself is cut short now gets nil rather than the context's error. That's what the spec says of a broadcast with no other peer.

### 2. A deadline counts against a peer, a cancellation doesn't

A peer that hasn't answered by the deadline had its chance, and an operator needs its address: today a hung peer behind a 5-second caller leaves no trace. `peerErrorType` already names it `timeout`, unless the deadline was set with a cause, as `context.WithTimeoutCause` does: `net/http` then returns the cause, and the peer is counted under the returned error's Go type instead, usually `*url.Error`. Nothing here sets one, and the peer is still counted, logged and named, so that's left alone. A cancellation comes from the sender, mostly a replica stopping, and says nothing about the peer, so a cancelled broadcast counts and logs nobody, as now. Acceptances still end a peer's run of failures in both cases.

Telling the two apart peer by peer, from each post's own error, was rejected: a cancellation can carry a cause, and `net/http` and the retry library return the cause instead of `context.Canceled`. The broadcast's context answers for all of them.

`TestPublishReturnsWhenItsContextEnds` asserts the opposite for a deadline, so it changes: the hung peer is counted once, as `timeout`, and logged once. A cancellation case takes over its original assertions.

This has to ship with Decision 3. A heartbeat's deadline, 10 seconds by default, ends before the HTTP client's 30, so without this decision a hung peer would stop being counted at all.

### 3. Each heartbeat's send gets one interval

`beat` sends on a context that ends after the heartbeat interval. A send that hangs returns in time for the next tick, so the age check runs every interval and the next heartbeat goes out.

One interval, because it's the longest limit that doesn't delay the next heartbeat. The default timeout of three intervals absorbs an abandoned send. A timeout of two intervals or less, which `Settings` allows, doesn't: with 10 and 15 seconds, one abandoned send is reported as an outage, and at exactly two intervals there's no margin, since the abandoned send returns just after its deadline. The godoc and README of `HeartbeatTimeout` say so. A setting of its own was rejected: nobody would have a reason to change it.

Sending from a goroutine of its own, leaving the loop to check, was rejected: hung sends would pile up unless something stopped them, and that something is a deadline.

On Redis the deadline also ends the read on the stuck connection, so the client can drop it and dial again rather than wait for the operating system to notice.

### 4. Where the tests live

- `http/httpbroadcast`: the scenarios of the new requirement, on `Publish` with a peer that hangs. The case cancelled after a peer accepted has to cancel once the sender has that peer's answer, not once the peer has the request, or the cancellation can cut the accepting post short. A `RoundTripper` around the test network's transport reports that moment.
- `broadcast`: the three heartbeat scenarios, over a fake backend whose sends hang until their context ends. They run in a `testing/synctest` bubble at the default settings, as `schedule`'s tests do. The existing hand-moved test clock can't be used: the deadline runs on real time, so the two would disagree.

A test of a healthy replica beside a hung HTTP peer, over both modules, would sit in `httpbroadcast`, whose `go.mod` requires a released `broadcast`, so CI would run it against the unfixed heartbeat. The third heartbeat scenario covers the same behaviour with a backend that delivers and then hangs.

## Risks / Trade-offs

- [An app upgrades `broadcast` but not `httpbroadcast`] → a hung peer stops being counted by heartbeats, because their deadline ends first and the old `httpbroadcast` ignores peers then. Nothing else gets worse. `broadcast`'s README says to upgrade the two together.
- [Peer failures rise after the upgrade] → they were happening and not reported. Heartbeats to a hung peer also fail every 10 seconds now instead of about every 30. The log still gets one line per run of failures, but these runs weren't logged before, and a slow peer can start many: one that answers in 7 seconds accepts each heartbeat, which ends its run, and misses each 5-second cache drop, which starts another. That's at most about one line per heartbeat interval for each such peer, and it names a peer that really is too slow for its callers.
- [A broadcast sent with almost no time left counts healthy peers] → accepted. The caller's deadline is all there is to judge by, and the count says which broadcasts run out of time.
- [A backend that takes longer than an interval to send] → its heartbeats are all abandoned, so it's reported as an outage unless they arrive anyway. At 10 seconds a message, it is one.
- [A backend that ignores its context] → still hangs the loop, and already breaks the documented contract, which stopping the app relies on too.

## Migration Plan

One pull request bumping both modules. Neither needs the other's new version to build or pass its tests, so there's no release order. Apps take both with `go get`.

## Docs rollup at archive

Two points go into `docs/broadcast.md`: under the heartbeat section, why each send gets one interval, and under httpbroadcast's success rule, why a deadline counts against a peer and a cancellation doesn't.

## Review record

### Round 1

1. **A peer that answered was counted as `timeout`** (Decision 2). Once a post's context has ended, `backoff.Retry` returns the context's error in place of a failure it would have retried. So a peer that answered 503, or refused the connection, lost its own reason when the deadline passed before its next attempt: in `error.type`, in the log line and in the broadcast's error. An operator would have looked for a hung peer that wasn't one. It's new with Decision 2, since a passed deadline counted nobody before.
   - `send` keeps the last attempt's failure and returns it whenever it's one Retry would have retried, so the peer is counted as `unavailable` or `dial_failed`. The broadcast's error still wraps only the context's.
   - An attempt cut off in flight by the deadline is still `timeout`, a dial included: `net/http` returns the context's error for it, which isn't retried, so it never passes for a refused connection.
   - A cancelled broadcast still counts and logs nobody. Its error now carries the peer's own reason too.
   - The README's `error.type` list says that each type is the last attempt's.

## Outcome

Built as designed, in one pull request: `httpbroadcast` 0.4.1 and `broadcast` 0.5.2. The one fix from review is in the review record: a peer that answered before the deadline keeps its own reason.

Both fixes were also run together once, outside the committed tests: a healthy replica beside a peer that never answers reported no missed heartbeats, and the peer was logged once.

Both docs points are in `docs/broadcast.md`.

Open follow-ups, neither caused by this change:

- Some of `broadcast`'s older tests fail now and then under `-race`, with or without this change. `TestUndecodableFramesLogOncePerRun` is the worst, at about 2 in 100 runs, probably because the first heartbeat can land between the bad frames it injects.
- A connection dropped on a peer's last allowed attempt appears to be counted under the retry library's wrapper type, `*backoff.PermanentError`, rather than `*url.Error`. Seen with one attempt allowed, and not looked into.
