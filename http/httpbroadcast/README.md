# http/httpbroadcast

A [broadcast](../../broadcast/README.md) backend that carries frames over HTTP between a service's replicas, each running a server of its own. Every broadcast resolves a headless service's DNS name afresh and posts the frame to every replica it finds, retrying only a replica that certainly didn't receive it, and a replica accepts a frame only from a peer that authenticates by mutual TLS or a pre-shared key, answering before any subscriber runs.

## Configuration

The backend's section sits under http in the app's broadcast section, beside broadcast's own keys, and is marked `validate:"-"` there. The backend validates it when one of its halves opens, and only when mode is http, reporting each problem under http., such as http.publish.service: a staged section never fails startup until mode selects it.

| Field | Type | Description |
|-------|------|-------------|
| publish | PublishConfig | Sending: where the peers are, the client that reaches them and the key it sends. See below. |
| subscribe | SubscribeConfig | Receiving: the server frames arrive on, and the keys it accepts. See below. |

### publish

| Field | Type | Description |
|-------|------|-------------|
| service | string | The DNS name every replica's address resolves from, such as a Kubernetes headless service. Required. Resolved afresh on every broadcast, never cached. |
| port | int | The port every replica's server listens on: the same value as subscribe.port. Required, from 1 to 65535. |
| pre_shared_keys | list of configvalue.String | The keys this replica may send; the first is sent as a bearer token. Empty sends none, for peers that authenticate by client certificate. Each may be a file: URI, re-read as it rotates. |
| tls, proxy and the rest of httpclient.Config | httpclient.Config | The client's operator config, squashed into publish. See [http/httpclient](../httpclient/README.md). With tls.enabled, tls.server_name is required, reported as http.publish.tls.server_name: peers are dialled by address, and every peer's certificate is verified against that one name. |

### subscribe

| Field | Type | Description |
|-------|------|-------------|
| pre_shared_keys | list of configvalue.String | The keys the server accepts as a bearer token, any of them, compared in constant time. Each may be a file: URI, re-read as it rotates. |
| peer_name | string | The DNS name a client certificate must carry among its subject alternative names to authenticate, compared without case, usually the shared name in publish.tls.server_name, so another workload holding a certificate from the same CA can't send frames. Required when peers authenticate by client certificate alone, or opening fails with ErrNoPeerName; empty, no certificate authenticates. |
| host, port, tls and the rest of httpserver.Config | httpserver.Config | The server's operator config, squashed into subscribe. See [http/httpserver](../httpserver/README.md). port is required and must equal publish.port, or opening fails under http.subscribe.port (ErrPortMismatch when they differ): peers are dialled on publish.port, so a server listening elsewhere, a random port included, never receives a frame. They're separate keys only because they configure different halves. |

How the publish half retries and how large a frame the subscribe half accepts are the developer's, the same in every environment: they're Settings, supplied with WithSettings or AsSettings, with no mapstructure keys. Each zero means its default, and a negative one fails the backend's build, named by its field path, such as Settings.Publish.RetryAttempts.

| Field | Type | Description |
|-------|------|-------------|
| Publish.RetryAttempts | int | How many times a frame is tried on a peer that certainly didn't receive it: the connection never opened, or it answered 503. Zero means 3. |
| Publish.RetryMaxDelay | time.Duration | Caps the jittered, growing wait between attempts, which starts at 50ms. Zero means 1s. |
| Subscribe.BodyLimit | configsize.Bytes | The largest frame the server accepts, such as configsize.MiB; a larger one is answered 413. Zero means 1 MiB. |

The client and server run at httpclient's and httpserver's default developer settings, their timeouts and connection limits among them, which the backend doesn't change and which publish and subscribe hold no key for.

Upgrading to 0.4.1: a peer that hasn't answered by a broadcast's deadline is now counted on `broadcast.http.peer.failures`, with error.type timeout, and logged, so an alert on it may start firing for peers that already hung. Such a broadcast now returns nil when another peer accepted it, rather than the deadline's error. Upgrade broadcast to 0.5.2 with it, so a hung peer doesn't hold up heartbeats either.

Upgrading to 0.4.0: `publish.retry_attempts`, `publish.retry_max_delay` and `subscribe.body_limit` are no longer operator config: each is the Settings field of the same name in Go (`Settings.Publish.RetryAttempts`, `Settings.Publish.RetryMaxDelay`, `Settings.Subscribe.BodyLimit`), supplied with `httpbroadcast.WithSettings`. The client's and server's timeouts and connection limits, such as `publish.timeout` and `subscribe.read_timeout`, which httpclient 0.5.0 and httpserver 0.11.0 made developer settings, have no key either, and stay at those modules' defaults. Remove them from config files, where they now fail startup as unknown keys unless the app allows unknown keys, and from the environment, such as `MY_SVC_BROADCAST_HTTP_SUBSCRIBE_BODY_LIMIT`: a stale variable is ignored without a word, and the backend falls back to its Settings or the defaults. New takes the Settings before its Params, `New(s, p)`, and checks them. broadcast 0.5.0 no longer registers its local backend itself, so with httpbroadcast the only backend registered, an unset mode selects http.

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
| PublishConfig | The publish half's operator config, with httpclient.Config squashed in. |
| SubscribeConfig | The subscribe half's operator config, with httpserver.Config squashed in. |
| Settings | The backend's developer settings: Publish and Subscribe, described under Configuration. Each zero means its default; New checks them. |
| PublishSettings | The publish half's retry settings: RetryAttempts and RetryMaxDelay. |
| SubscribeSettings | The subscribe half's frame size limit: BodyLimit. |
| WithSettings | Supplies the app's Settings, which Module's backend is built with. Without it, the defaults. |
| AsSettings | Annotates a Settings value, for fx.Supply, or a constructor returning one first, for fx.Provide, to provide the app's Settings. Panics on anything else, such as a constructor returning a pointer. |
| DefaultRetryAttempts | 3, the attempts per peer when Settings.Publish.RetryAttempts is zero. |
| DefaultRetryMaxDelay | 1s, the cap on the wait between attempts when Settings.Publish.RetryMaxDelay is zero. |
| DefaultBodyLimit | 1 MiB, a configsize.Bytes, the largest frame accepted when Settings.Subscribe.BodyLimit is zero. |
| Module | Registers the backend, built by New with the Settings WithSettings or AsSettings give, as http for broadcast's mode to select. Takes Config, an httpserver.Provider and an httpclient.Provider from the graph. broadcast builds every registered backend, so invalid Settings fail startup whichever backend the mode selects. |
| Backend | The http backend. Building it reads, binds and dials nothing; each half validates the whole Config when it opens, and builds its client or server at httpclient's or httpserver's default settings. |
| New | Returns a Backend over the Settings and Params, as New(s, p), failing with every problem with the Settings under its field path. |
| Params | New's input from the graph, beside the Settings: Config, ServerProvider, ClientProvider, and optional Resolver, Logger and MeterProvider. |
| Backend.OpenPublisher | Validates the Config, builds the client and opens the first pre-shared key. |
| Backend.OpenSubscriber | Validates the Config, refuses to open without authentication (ErrNoAuthentication) or, relying on certificates alone, without a peer name (ErrNoPeerName), opens the accepted keys, and builds, binds and starts the server, which answers 503 until the receiver serves. |
| Config.Validate | Returns the problems with both halves' operator config and the backend's own, each under its key: a missing service or port, a port out of range, a missing publish.tls.server_name with TLS enabled, and a subscribe.port that is unset or differs from publish.port. The backend's own checks aren't validate tags, so a failed tag in the client's or server's config never hides them: when a half opens, one report lists every problem. |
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

Build the backend with the Providers and the Settings, and hand it to broadcast's constructors as their Backend:

```go
backend, err := httpbroadcast.New(httpbroadcast.Settings{
	Subscribe: httpbroadcast.SubscribeSettings{BodyLimit: 4 * configsize.MiB},
}, httpbroadcast.Params{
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

List the module beside broadcast's, with httpserver's and httpclient's, whose Providers it builds its server and client through, take its Config from the app's broadcast section, and supply its Settings when the defaults don't fit:

```go
fx.Options(
	broadcast.Module,
	httpbroadcast.Module,
	httpbroadcast.WithSettings(httpbroadcast.Settings{
		Subscribe: httpbroadcast.SubscribeSettings{BodyLimit: 4 * configsize.MiB},
	}),
	httpserver.Module,
	httpclient.Module,
	fx.Provide(func(c AppConfig) broadcast.Config { return c.Broadcast.Config }),
	fx.Provide(func(c AppConfig) httpbroadcast.Config { return c.Broadcast.HTTP }),
)
```

With httpbroadcast the only backend registered, an unset mode selects it; beside broadcast.ProvideLocal or another backend, mode is required.

The receiving server is the backend's own, built by hand through the Provider, so it isn't in httpserver's running group: httphealth's readiness and drain tracking don't follow it. broadcast's Receiver.Check stands in for readiness.

#### How a broadcast travels

Each broadcast resolves publish.service and posts the frame, as application/x-protobuf, to every address on publish.port at once. In a dual-stack cluster the name answers with an IPv4 and an IPv6 address for every pod, so the sender posts only to the IPv4 addresses when there are any, and to the IPv6 ones otherwise: each pod gets each frame once. The sender recognises its own address among them by its network interfaces, still posts to itself so its heartbeat's echo comes back, and doesn't count its own answer: the broadcast succeeds when another peer answered 202 or there's no other peer, and otherwise fails naming every peer that didn't. That holds when its context ends before every peer has answered too: a broadcast another peer accepted succeeds even when its deadline passes, and one that fails also matches the context's error.

Every peer that didn't accept is counted on broadcast.http.peer.failures, with error.type refused (any answer but 202 and 503), unavailable (still 503 once the retries or the broadcast's deadline ran out), dial_failed (the connection never opened) or timeout (no answer in time, by the broadcast's deadline included). Each is the last attempt's: a peer that answered 503 just before the deadline is unavailable, not a timeout. Only the first failure of each peer's run logs at Warn, until that peer next answers 202 or leaves the service's answer, so a peer that's down doesn't flood the log with every broadcast and heartbeat, and a pod that later reuses a gone pod's address has its first failure logged. A cancelled broadcast, as a heartbeat is when its replica stops, logs and counts no peer: the sender gave up, which says nothing about the peers.

A post is retried only when the connection never opened, or the peer answered 503 because it isn't serving: anything else, a timeout after the request went out included, may have delivered the frame, and a retry could deliver it twice. A replica answers 202 once a frame is queued for its subscribers, never with their result, so no subscriber's error reaches the sender. It answers 401 to a peer that didn't authenticate, 415 to a body that isn't a frame's media type, 413 to one over Settings.Subscribe.BodyLimit, 400 to one that doesn't decode, and 503 whenever its receiver isn't serving, checked again once the body is in, so a frame arriving as the receiver stops is refused rather than queued: its server is bound and answering from the moment the subscribe half opens, so a starting replica refuses at once and the sender's retry reaches it once it serves, and it keeps answering 503 from the moment its receiver stops, through its drain.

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
