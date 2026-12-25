# Proposal

## Why

One peer or backend that hangs, rather than failing, makes broadcasts and heartbeats report the wrong thing:

- **A delivered broadcast fails.** When a broadcast's deadline passes while one HTTP peer hangs, `httpbroadcast` returns the deadline's error without looking at what the other peers answered. The sender is told it failed though other replicas have the message, its own subscribers are skipped, and nothing says which peer hung. While one peer hangs, every cache drop `cachetiered` sends meets this: it gives a broadcast 5 seconds, and the HTTP client waits 30.
- **An outage goes unreported.** `broadcast` sends each heartbeat with no deadline, from the loop that also reports missed ones. While a send hangs, nothing is logged or counted, and if it never returns, that replica never sends another heartbeat, even once the backend works again.
- **A healthy replica reports an outage.** Over HTTP, a hung peer holds each heartbeat's send for the client's 30 seconds, which is also the default heartbeat timeout. A replica that hears from no other healthy one in between, such as one of a pair whose other half hangs, then logs and counts missed heartbeats, and its heartbeat check fails briefly.

## What Changes

- An HTTP broadcast whose deadline passes, or that's cancelled, succeeds when another peer accepted it or there's no other peer. When it fails, the error still matches the context's and now names each peer that didn't accept.
- **Behaviour change:** a peer that hasn't answered by the broadcast's deadline is counted and logged like any other that didn't accept, with `error.type` `timeout`. Until now neither happened. A peer cut off by a cancellation, as when a replica stops, still isn't.
- Each heartbeat gets one heartbeat interval to be sent, then is abandoned, and the next goes out on time.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `httpbroadcast`: adds a requirement for a broadcast whose context ends before every peer answers, and exempts a cancelled broadcast from counting peers, which the README already said and the spec didn't.
- `broadcast`: adds a requirement that a heartbeat which can't be sent is abandoned after one interval.

## Impact

- `http/httpbroadcast`: internals and README. Patch bump, 0.4.0 to 0.4.1.
- `broadcast`: internals, godoc and README. Patch bump, 0.5.1 to 0.5.2.
- No exported API, config or settings change in either, and no new dependency.
- No other module changes. `redis/redisbroadcast` already returns when a publish's context ends, and `cache/cachetiered` stops counting a drop another replica accepted as failed.
- One pull request.
