# http/httpbroadcast

A [broadcast](../../broadcast/README.md) backend that carries frames over HTTP between a service's replicas, each running a server of its own. Every broadcast resolves a headless service's DNS name afresh and posts the frame to every replica it finds, retrying only a replica that certainly didn't receive it, and a replica accepts a frame only from a peer that authenticates by mutual TLS or a pre-shared key, answering before any subscriber runs.

## Configuration

The backend's section sits under http in the app's broadcast section, beside broadcast's own keys, and is marked `validate:"-"` there. The backend validates it when one of its halves opens, and only when mode is http, reporting each problem under http., such as http.publish.service: a staged section never fails startup until mode selects it.

| Field | Type | Description |
|-------|------|-------------|
| publish | PublishConfig | Sending: where the peers are, the client that reaches them, the key it sends and how it retries. See below. |
| subscribe | SubscribeConfig | Receiving: the server frames arrive on, and the keys it accepts. See below. |

### publish

| Field | Type | Description |
|-------|------|-------------|
| service | string | The DNS name every replica's address resolves from, such as a Kubernetes headless service. Required. Resolved afresh on every broadcast, never cached. |
| port | int | The port every replica's server listens on: the same value as subscribe.port. Required, from 1 to 65535. |
| pre_shared_keys | list of configvalue.String | The keys this replica may send; the first is sent as a bearer token. Empty sends none, for peers that authenticate by client certificate. Each may be a file: URI, re-read as it rotates. |
| retry_attempts | int | How many times a frame is tried on a peer that certainly didn't receive it: the connection never opened, or it answered 503. Zero means 3. |
| retry_max_delay | duration | Caps the jittered, growing wait between attempts, which starts at 50ms. Zero means 1s. |
| timeout, dial_timeout and the rest of httpclient.Config | httpclient.Config | The client's settings, squashed into publish. See [http/httpclient](../httpclient/README.md). With tls.enabled, tls.server_name is required, reported as http.publish.tls.server_name: peers are dialled by address, and every peer's certificate is verified against that one name. |

### subscribe

| Field | Type | Description |
|-------|------|-------------|
| pre_shared_keys | list of configvalue.String | The keys the server accepts as a bearer token, any of them, compared in constant time. Each may be a file: URI, re-read as it rotates. |
| body_limit | configsize.Bytes | The largest frame the server accepts, a size such as 1MiB or 1048576, where MB is 10^6 bytes and MiB 2^20; a larger one is answered 413. Zero means 1 MiB. |
| peer_name | string | The DNS name a client certificate must carry among its subject alternative names to authenticate, compared without case, usually the shared name in publish.tls.server_name, so another workload holding a certificate from the same CA can't send frames. Required when peers authenticate by client certificate alone, or opening fails with ErrNoPeerName; empty, no certificate authenticates. |
| host, port, tls and the rest of httpserver.Config | httpserver.Config | The server's settings, squashed into subscribe. See [http/httpserver](../httpserver/README.md). port is required and must equal publish.port, or opening fails under http.subscribe.port (ErrPortMismatch when they differ): peers are dialled on publish.port, so a server listening elsewhere, a random port included, never receives a frame. They're separate keys only because they configure different halves. |

**Authentication is required.** The subscribe half refuses to open, failing startup with ErrNoAuthentication, unless the server requires and verifies client certificates (tls.enabled with a client_ca, and client_auth unset or require_and_verify) or accepts at least one pre-shared key; relying on certificates alone also needs peer_name, or it fails with ErrNoPeerName. A request then passes with a client certificate the server verified that names peer_name, or a bearer key it accepts.

**Keys over plain HTTP travel in the clear.** Keys work without TLS, for clusters whose mesh or network policy already encrypts and restricts pod traffic. Without that, anyone who can read pod traffic can take a key and inject frames into every replica: use TLS, ideally with client certificates.

```yaml
broadcast:
  mode: http
  http:
    publish:
      service: orders-broadcast.orders.svc.cluster.local
      port: 8095
      pre_shared_keys: [file:///var/run/secrets/broadcast/key]
    subscribe:
      port: 8095
      pre_shared_keys: [file:///var/run/secrets/broadcast/key]
```

## Exported Members

| Name | Description |
|------|-------------|
| Config | The backend's section: Publish and Subscribe. |
| PublishConfig | The publish half's settings, with httpclient.Config squashed in. |
| SubscribeConfig | The subscribe half's settings, with httpserver.Config squashed in. |
| DefaultRetryAttempts | 3, the attempts per peer when retry_attempts is zero. |
| DefaultRetryMaxDelay | 1s, the cap on the wait between attempts when retry_max_delay is zero. |
| DefaultBodyLimit | 1 MiB, a configsize.Bytes, the largest frame accepted when body_limit is zero. |
| Module | Registers the backend, built by New, as http for broadcast's mode to select. Takes Config, an httpserver.Provider and an httpclient.Provider from the graph. |
| Backend | The http backend. Building it reads, binds and dials nothing; each half validates the whole Config when it opens. |
| New | Returns a Backend over its Params. |
| Params | New's input: Config, ServerProvider, ClientProvider, and optional Resolver, Logger and MeterProvider. |
| Backend.OpenPublisher | Validates the Config, builds the client and opens the first pre-shared key. |
| Backend.OpenSubscriber | Validates the Config, refuses to open without authentication (ErrNoAuthentication) or, relying on certificates alone, without a peer name (ErrNoPeerName), opens the accepted keys, and builds, binds and starts the server, which answers 503 until the receiver serves. |
| Config.Validate | Returns both halves' problems and the backend's own, each under its key: a missing service or port, a port out of range, a negative retry setting or body_limit, a missing publish.tls.server_name with TLS enabled, and a subscribe.port that is unset or differs from publish.port. The backend's own checks aren't validate tags, so a failed tag in the client's or server's settings never hides them: when a half opens, one report lists every problem. |
| Resolver | Resolves a host name to addresses. *net.Resolver implements it. |
| AsResolver | Annotates a Resolver, or a constructor returning one, to provide it as the backend's Resolver. |
| WithResolver | Supplies a Resolver as the backend's. |
| ErrNoAuthentication | The subscribe half was asked to open with neither verified client certificates nor a pre-shared key. |
| ErrNoPeers | The service name resolved to no address. Carries the name. |
| ErrPeerRefused | A peer answered something other than 202, or still answered 503 once the retries ran out. Carries the status. |
| ErrNoPeerName | The subscribe half was asked to rely on client certificates alone with subscribe.peer_name empty. |
| ErrPortMismatch | subscribe.port differs from publish.port. Reported under http.subscribe.port. |

## Usage

### Standalone

Build the backend with the Providers and hand it to broadcast's constructors as their Backend:

```go
backend, err := httpbroadcast.New(httpbroadcast.Params{
	Config:         cfg.Broadcast.HTTP,
	ServerProvider: httpserver.NewProvider(httpserver.ProviderParams{Logger: logger}),
	ClientProvider: httpclient.NewProvider(httpclient.ProviderParams{Logger: logger}),
	Logger:         logger,
})
if err != nil {
	return err
}
```

### With fx

List the module beside broadcast's, with httpserver's and httpclient's, whose Providers it builds its server and client through, and take its Config from the app's broadcast section:

```go
fx.Options(
	broadcast.Module,
	httpbroadcast.Module,
	httpserver.Module,
	httpclient.Module,
	fx.Provide(func(c AppConfig) broadcast.Config { return c.Broadcast.Config }),
	fx.Provide(func(c AppConfig) httpbroadcast.Config { return c.Broadcast.HTTP }),
)
```

The receiving server is the backend's own, built by hand through the Provider, so it isn't in httpserver's running group: httphealth's readiness and drain tracking don't follow it. broadcast's Receiver.Check stands in for readiness.

#### How a broadcast travels

Each broadcast resolves publish.service and posts the frame, as application/x-protobuf, to every address on publish.port at once. In a dual-stack cluster the name answers with an IPv4 and an IPv6 address for every pod, so the sender posts only to the IPv4 addresses when there are any, and to the IPv6 ones otherwise: each pod gets each frame once. The sender recognises its own address among them by its network interfaces, still posts to itself so its heartbeat's echo comes back, and doesn't count its own answer: the broadcast succeeds when another peer answered 202 or there's no other peer, and otherwise fails naming every peer that didn't.

Every peer that didn't accept is counted on broadcast.http.peer.failures, with error.type refused (any answer but 202 and 503), unavailable (still 503 once the retries ran out), dial_failed (the connection never opened) or timeout. Only the first failure of each peer's run logs at Warn, until that peer next answers 202 or leaves the service's answer, so a peer that's down doesn't flood the log with every broadcast and heartbeat, and a pod that later reuses a gone pod's address has its first failure logged. Posts cut short because the broadcast's own context ended, as heartbeats are when a replica stops, are neither logged nor counted: they say nothing about the peer.

A post is retried only when the connection never opened, or the peer answered 503 because it isn't serving: anything else, a timeout after the request went out included, may have delivered the frame, and a retry could deliver it twice. A replica answers 202 once a frame is queued for its subscribers, never with their result, so no subscriber's error reaches the sender. It answers 401 to a peer that didn't authenticate, 415 to a body that isn't a frame's media type, 413 to one over body_limit, 400 to one that doesn't decode, and 503 whenever its receiver isn't serving, checked again once the body is in, so a frame arriving as the receiver stops is refused rather than queued: its server is bound and answering from the moment the subscribe half opens, so a starting replica refuses at once and the sender's retry reaches it once it serves, and it keeps answering 503 from the moment its receiver stops, through its drain.

#### The headless service

Peers come from DNS, so the service must be headless (clusterIP: None), answering with every pod's address, and must publish addresses that aren't ready yet: a starting pod isn't in a headless service's answer until it's ready, so its own heartbeat could never come back, and peers would skip it until then.

```yaml
apiVersion: v1
kind: Service
metadata:
  name: orders-broadcast
spec:
  clusterIP: None
  publishNotReadyAddresses: true
  selector:
    app: orders
  ports:
    - name: broadcast
      port: 8095
```

#### Mutual TLS

Give every replica a certificate for one shared name, such as orders-broadcast, issued by a CA every replica trusts. The server requires and verifies client certificates against it and accepts only those naming peer_name, and the client verifies every peer against the shared name in server_name. Set both to the shared name: a cluster-wide issuer gives other workloads certificates from the same CA, and peer_name is what keeps them out.

```yaml
publish:
  tls:
    enabled: true
    ca: file:///etc/broadcast/ca.pem
    server_name: orders-broadcast
    cert: file:///etc/broadcast/tls.crt
    key: file:///etc/broadcast/tls.key
subscribe:
  peer_name: orders-broadcast
  tls:
    enabled: true
    cert: file:///etc/broadcast/tls.crt
    key: file:///etc/broadcast/tls.key
    client_ca: file:///etc/broadcast/ca.pem
```

#### Rotating a key

Receivers accept any key in their list, and senders send their first, so a key rotates without dropping frames:

1. Add the new key to every replica's subscribe.pre_shared_keys, and wait for the files to roll out.
2. Make it the first of every replica's publish.pre_shared_keys.
3. Remove the old key from both lists.

Keys given as file: URIs are re-read as the files change, so a mounted secret rotates without a restart.
