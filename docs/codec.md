# Codecs

[codec/README.md](../codec/README.md) says how to build a chain and encode or decode with it, and [http/httpnegotiation/README.md](../http/httpnegotiation/README.md) how HTTP plugs codecs in. This page says why codecs live outside http, and why each consumer collects its own. The full discussion is in the [add-codec](../openspec/changes/archive/2026-12-07-add-codec/design.md) change.

## Codecs sit outside http

A codec reads one value from an `io.Reader` and writes one to an `io.Writer`, and a chain picks a codec by media type, order and what each codec can take. Nothing in either is about HTTP. They started in httpnegotiation because HTTP was their first consumer, but broadcasts and message payloads need the same JSON, protobuf and protojson codecs and the same chain rules. Importing httpnegotiation for them would pull httpproblem and an Accept-header parser into every app that only publishes a message, and copying the chain would leave two sets of ordering and overlap rules to keep in step by hand.

So `codec` holds the interfaces, the codecs and the chain, and depends on nothing but the standard library and, in `codec/protobuf` only, google.golang.org/protobuf. The go command builds only imported packages, so an app that never imports `codec/protobuf` doesn't compile protobuf. httpnegotiation keeps its names as aliases of `codec`'s, so its callers compile unchanged, and builds its `Negotiator` on a `codec.Chain`, adding only what is HTTP: binding a request, Accept negotiation and the HTTP failures.

A chain takes a bare media type, not a full content type. Every caller already parses its header or envelope field once for its own use, so parsing again inside the chain would cost a `mime.ParseMediaType` call per payload for nothing.

## Each consumer owns its codec group

`codec` exports no Module and no fx group. A group belongs to the module that collects it: httpnegotiation's `group:"httpnegotiation:codec"` reaches every router and REST client, and a broadcast or message module brings its own. One shared group would mean that plugging a codec into an app's HTTP API could change the wire format its replicas agree on for broadcasts, which nobody asked for. Plugging the same codec into two groups takes one provide call per consumer, and the codec itself is written once.
