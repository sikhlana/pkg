# testing/dialertest

A test helper for [dialer](../../dialer/README.md): a conformance suite that proves a backend keeps dialer's contract, for the authors of backends, before a database driver, a broker or an HTTP client runs over it.

## Configuration

None. The suite takes a function that returns the backend, and no settings.

## Exported Members

| Name | Description |
|------|-------------|
| Conformance | Runs dialer's backend contract as subtests, one per case, so a failure names the case. Each subtest calls the given function for a new backend, not opened, and closes it once when it ends, whether it passed or failed. The backend has to reach 127.0.0.1 of the test process, where the suite listens. |

## Usage

### Standalone

A backend's own tests run the suite against it. Return a new backend for each call, not opened, which reaches the test process on 127.0.0.1. One over a server or a proxy that the test runs in its own process does:

```go
func TestConformance(t *testing.T) {
	t.Parallel()

	relay := startRelay(t) // an in-process server the backend goes through

	dialertest.Conformance(t, func(*testing.T) dialer.Backend {
		return relaydialer.New(relay.Addr())
	})
}
```

The suite checks that:

- a connection keeps net.Conn's contract: deadlines in the past, the present and the future, and reads, writes and closing at once. These are the cases of golang.org/x/net/nettest's TestConn, each a subtest of its own;
- a read, and a write, that waits until its deadline passes fails with an error that matches os.ErrDeadlineExceeded and reports a timeout;
- a connection outlives the context it was dialled with, which every case ends as soon as the dial returns;
- closing a connection ends a read, and a write, that waits on it;
- a connection's remote address, dialled through the same backend, reaches the same server;
- a backend dials before it's opened, and goes on dialling after;
- a dial that waits for its server holds up none of the others made meanwhile;
- a dial ends with its context, failing with an error that matches the context's, and the next one works;
- an address that's refused fails that dial alone;
- a backend that was never opened closes without an error;
- a backend that has closed refuses to dial.

A call gets a second to return once what it waits for has ended, closing a connection as a case ends gets a second too, and every other call gets five. A backend that never answers fails its case rather than hanging it: nettest gives each of its cases a minute, and the suite closes their connections after 10 seconds. That holds for a call that never returns too, after which the cases of nettest's still to come fail at once. Subtests run one after another, and finish before Conformance returns. Run them under the race detector.

Two cases, a slow dial and a dial's context, need an address that never answers. The suite makes one on Unix only, and skips them elsewhere.

There's no fake here. A test that needs a way out it controls registers a backend of a few lines with dialer.ProvideBackend, or hands one to dialer.New.

### With fx

The suite tests a backend by itself, without an app. To test how an app's entries reach a backend, list dialer's Module and the backend's own under fxtest, as the app does.
