# gRPC

Why [grpc/grpcserver](../grpc/grpcserver/README.md) and httpserver's unencrypted HTTP/2 and shutdown signal make the promises they do.

## connect-go v2, on the HTTP stack the library already has

grpcserver serves services through connect-go v2, whose handlers are ordinary net/http handlers. A gRPC server is then an httpserver server like any other: one runner model, TLS that rotates through tlsconfig, client IP resolution, ordered middleware, readiness, draining and telemetry, with nothing rebuilt beside them. Clients still speak gRPC, and gRPC-Web and Connect's own protocol come with it, the last also over HTTP/1.1.

grpc-go was the other candidate. Its own server, run on a listener of its own, would have meant rebuilding everything httpserver gives a server. Its `ServeHTTP`, which serves through net/http, is experimental, and grpc-go's docs say it's slower, lacks features and ignores grpc-go's server options. Within connect-go, v2 over v1: its interceptors wrap the whole call, so they see every call before any message is decoded and an auth interceptor can refuse a call on its headers alone, and only an error a handler builds on purpose reaches the wire, which v1 can't promise without workarounds.

## Its own named server, never a shared port

Each gRPC server is a named httpserver server of its own, provided by grpcserver as httprouter provides routers, run by `httpserver.ProvideRunner` and wrapped by `httpserver.ProvideMiddleware`. Sharing a port with an httprouter server was the alternative, dispatching by content type in front of Echo. Echo's per-request settings would fight gRPC there: its context timeout would end streams after seconds, its body limit would cap messages and CSRF would run on every call.

## Unencrypted HTTP/2 is the code's call, per server

gRPC needs HTTP/2, and without TLS its clients connect with prior knowledge. httpserver therefore takes a per-server switch, set by the code that provides the server through its `Spec`, that adds unencrypted HTTP/2 beside HTTP/1.1 when TLS is off. It isn't operator config: whether a server's clients speak HTTP/2 without TLS is decided by what the server serves, not by a deployment, and the app's other plaintext servers stay HTTP/1.1-only. net/http has served unencrypted HTTP/2 natively since Go 1.24, so no h2c wrapper is involved.

## Streams end cleanly when the server shuts down

Requests outlive the server's context on purpose, so a drain lets them finish, but a stream that runs as long as its client stays would hold the drain until the shutdown timeout cut it, and the runner would report a crash on every deploy. httpserver therefore gives each request a signal that fires when its server shuts down, once the drain delay has passed and the server stops accepting connections, and grpcserver ends every open stream with `Unavailable` when it fires, so clients reconnect to another replica. Cancelling the handler's context isn't enough on its own: connect-go v2's `Receive` takes no context and reads the request body, which a cancelled context doesn't unblock, so the server also sets the request's read deadline to now, and its write deadline a second ahead for a handler stuck sending to a client that stopped reading. Unary calls are left to finish within the shutdown timeout, as any other request is.

## Calls are bounded by their own deadline, not HTTP timeouts

Go's HTTP/2 server applies a server's read and write timeouts to each stream, so httpserver's 5s and 10s defaults would cut every stream within seconds. A call instead runs under the earlier of its client's deadline and a cap, the developer's `Settings.MaxCallDuration` in the server's Spec, five minutes by default, and the request's HTTP read and write deadlines are moved a second past the cap. The second matters: a deadline firing at the same instant as the call's would reset the stream before the `DeadlineExceeded` status reached the client, which would see `Internal` instead. The HTTP deadline is only a backstop for a handler that ignores its context. A stream blocked in `Receive` or `Send` can't see its context end either, so when the call's deadline passes the server frees it as it does at a shutdown, with the read deadline at now and the write deadline a second ahead. Otherwise a client that vanished without resetting its stream would hold the handler until the cap, and a shutdown meanwhile would time out. The cap applies to unary calls too, so on a public server a slow client can hold one stream for as long as it allows, and a public server's code lowers it.

## Errors stay off the wire, and the server keeps a record

connect-go v2 sends only an error a handler builds on purpose with its message; any other error goes out as a bare code, and an error from a downstream call is reduced to `Internal` rather than forwarded as this server's verdict. That keeps internal text, a database's address or a driver's message, away from clients. grpcserver adds the other half: every failure the client receives without a message of the handler's is logged on the server with its procedure, so it isn't lost, and a panic becomes `Internal`, logged with its stack. A context error after the call's own context ended isn't logged, since it's the caller's cancel, its deadline, the cap or the shutdown, not a fault.

## One span per call, named after the procedure

httpserver already starts a span for every request when the app has telemetry, so grpcserver starts none and names that span after the procedure instead, as httprouter names it after the route, with OpenTelemetry's RPC attributes and the code the client actually receives. A second span from connect-go's own instrumentation would have nested inside the first and needed providers httpserver already holds. A method no service registered is recorded as `_OTHER`, keeping the name the client sent on the span alone, so a client posting made-up method names can't create unbounded metric series.

## A call's status is its code's, not the wire's

A failed gRPC call is an HTTP 200 with its code in the trailers, so an access log that recorded the status sent would show every failure as a success. grpcserver reports each call's procedure and final code to httpserver's `requestinfo`, with the code's HTTP equivalent as the Connect protocol defines it, and [httpaccesslog](http.md#httpaccesslog-one-line-per-request-and-no-tokens-in-it) logs and filters by that: `INTERNAL` is a 500 whichever protocol carried it. It differs from a load balancer's log, which records the 200.

connect-go has the same table and doesn't export it, so grpcserver keeps its own, and a test compares it with the status a real server answers for each code. The report comes from the outermost built-in interceptor, which sees the code after a panic became `Internal` and a shutdown became `Unavailable`; an app's interceptor, inside those, can't.

A Connect GET answered as not modified is the one call whose code isn't recorded as it is. connect-go carries the 304 as an `Unknown` error, since a handler can only answer with a message or an error, so recording the code would count every successful revalidation of a cached response as a server fault. grpcserver records `OK` with a 304 instead, as connect-go's own OpenTelemetry package does.
