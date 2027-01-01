# http/httpnegotiation

HTTP content negotiation shared by an fx app's [http/httprouter](../httprouter/README.md) routers and [http/httprestclient](../httprestclient/README.md) REST clients: request bodies decode by their Content-Type, responses encode by the request's Accept header, and codecs plug in once for the whole app. Codecs claiming one media type form a chain by their order, and the first that can take a value handles it. The codec types, Ordered, JSON, the protobuf codecs, the chain-building sentinels and ErrTrailingData are the [codec](../../codec/README.md) module's, under their httpnegotiation names, so a codec written against either package plugs in through either.

## Configuration

httpnegotiation has no Config. Which codecs an app speaks is developer wiring: list Module for JSON and text, a codec module such as protobuf.Module, or plug one in with ProvideCodec.

## Exported Members

| Name | Description |
|------|-------------|
| Codec | codec.Codec, under its httpnegotiation name. Encodes and decodes the media types it claims, on io.Reader and io.Writer, so one codec serves routers and REST clients alike. A Codec that isn't an OrderedCodec counts as order 0. |
| Codec.MediaTypes | The bare media types the codec decodes, each exact (application/json) or a type range (text/*), without parameters. The first is the one a REST client lists in Accept. A codec claiming none is left out. |
| Codec.ContentType | The media type the codec writes, parameters included. Empty means decode-only: never offered for a response or used for a request body. |
| Codec.CanDecode | Reports whether the codec can decode into a target, before the body is read, so a codec that declines leaves the body whole for the next. |
| Codec.CanEncode | Reports whether the codec can encode a value. A codec that can't isn't offered for it. |
| Codec.Decode | Decodes a body read from a reader into a target. |
| Codec.Encode | Encodes a value to a writer. |
| OrderedCodec | codec.OrderedCodec, under its httpnegotiation name. A Codec with Order() int, declaring its place in every chain it joins, lowest first. |
| Ordered | Forwards to codec.Ordered, so wrapping through either package gives the same result. Returns a codec at an order, replacing any order it declares, so an app can place a codec it didn't write. Given its own result, it replaces the order rather than nesting. |
| JSON | codec.JSON, under its httpnegotiation name. The standard codec for application/json, on encoding/json, at order 100. Writes application/json; charset=utf-8, takes any value, and calls a type's json.Marshaler and json.Unmarshaler methods. |
| JSON.MediaTypes | Returns application/json. |
| JSON.ContentType | Returns application/json; charset=utf-8. |
| JSON.Order | Returns 100. |
| JSON.CanDecode | Reports true for any target. |
| JSON.CanEncode | Reports true for any value. |
| JSON.Decode | Decodes one JSON value, merging into what the target already holds, then reads the body to its end, so it blocks on a body kept open after a complete value until the body ends or its reader fails. Fails with ErrTrailingData at the first byte after the value that isn't JSON whitespace, and returns an error the reader gives after the value unchanged. |
| JSON.Encode | Writes the value as JSON, followed by a newline. |
| Text | The decode-only codec for text/*, at order 100. Copies a body into the target's body field and declines a target without one. |
| Text.MediaTypes | Returns text/*. |
| Text.ContentType | Returns the empty string: Text only decodes. |
| Text.Order | Returns 100. |
| Text.CanDecode | Reports whether the target points to a struct with a body field, as described under The body field. |
| Text.CanEncode | Reports false. |
| Text.Decode | Fills the target's body field from the body. |
| Text.Encode | Fails with errors.ErrUnsupported. |
| Module | Plugs JSON and Text into CodecGroup. An app that doesn't list it has no JSON codec at all. |
| Negotiator | Binds request bodies and encodes responses through the codecs it's built with. The zero Negotiator has none. Safe for concurrent use. |
| NewNegotiator | Returns a Negotiator with the given codecs in chain order, leaving out a nil codec, a nil pointer behind one, either wrapped by Ordered, or one claiming no media type. Fails with ErrDuplicateMediaType when two codecs of equal order claim overlapping media types, and with ErrInvalidMediaType for a claim no body could match. |
| Negotiator.Codecs | The codecs the Negotiator was built with, without a nil codec, in chain order. |
| Negotiator.Claims | Reports whether a codec claims a request's Content-Type, so Bind would decode its body or fail it as unsupported, without reading it. |
| Negotiator.Bind | Decodes a request's body into a target through the first codec in its media type's chain that can take the target, and reports whether a codec claimed it. An unclaimed body is left unread. |
| Exchange | A request and the response answering it: Request() *http.Request and Response() http.ResponseWriter. *echo.Context satisfies it. |
| Respond | Encodes a value in the codec best matching the request's Accept header, among those able to encode it, and writes it with a status and the codec's written media type. Negotiates through the Negotiator on the request's context. |
| NewContext | Returns a copy of a context carrying a Negotiator, for Respond. |
| FromContext | Returns the Negotiator a context carries, reporting false when it carries none. |
| CodecGroup | The fx group tag codecs plug in through: group:"httpnegotiation:codec". httprouter and httprestclient collect it. |
| ProvideCodec | Plugs the codec a constructor builds from the graph into CodecGroup. A constructor returning a nil Codec plugs in nothing. |
| Error | A negotiation failure the client caused, rendering through http/httpproblem with the status of its sentinel, a code, and a supported or available member. errors.Is matches its sentinel and its cause. |
| Error.Err | The sentinel: ErrMalformedBody, ErrUnsupportedMediaType or ErrNotAcceptable. |
| Error.MediaType | The body's media type for a 400 or a 415, and the Accept header for a 406, its lines joined when it came as several. |
| Error.Types | The media types a codec would decode into the target for a 415, or the value could be encoded in for a 406. |
| Error.Cause | The decoder's error for a 400, or the Accept header's parse error for a 406. |
| Error.Error | The sentinel's message, the media type and the cause, for logs and spans. A client never sees it. |
| Error.StatusCode | The sentinel's status: 400, 415 or 406. |
| Error.Code | malformed_body, unsupported_media_type or not_acceptable. |
| Error.Extensions | The supported member for a 415, or the available member for a 406, holding Types. |
| Error.Unwrap | The sentinel and, when set, the cause. |
| ErrMalformedBody | A request body its codec couldn't decode. Carries StatusCode 400. |
| ErrUnsupportedMediaType | A request body no claiming codec can decode into its target. Carries StatusCode 415. |
| ErrNotAcceptable | A request whose Accept header matches no codec able to encode the response, or can't be parsed. Carries StatusCode 406. |
| ErrNoCodec | Responding with no codec that writes, or without a Negotiator on the context. Carries no status, so it renders as a 500. |
| ErrDuplicateMediaType | codec.ErrDuplicateMediaType, the same value, so errors.Is matches either name. Two codecs of equal order claiming overlapping media types. Carries the media type and both codecs. |
| ErrInvalidMediaType | codec.ErrInvalidMediaType, the same value, so errors.Is matches either name. A codec claiming a media type no body could match: one that doesn't parse as type/subtype, carries parameters, or has * as its type. Carries the claim and the codec. |
| ErrTrailingData | codec.ErrTrailingData, the same value, so errors.Is matches either name. A JSON body with more than whitespace after its value. Binding reports it as the cause of an Error matching ErrMalformedBody. |
| protobuf.Codec | The codec module's protobuf.Codec, under its httpnegotiation name. The binary protobuf codec, at order 10. Decodes application/x-protobuf, application/protobuf and application/vnd.google.protobuf, writes application/x-protobuf, and takes proto.Message values only. |
| protobuf.Codec.MediaTypes | Returns the three protobuf media types, application/x-protobuf first. |
| protobuf.Codec.ContentType | Returns application/x-protobuf. |
| protobuf.Codec.Order | Returns 10. |
| protobuf.Codec.CanDecode | Reports whether the target is a proto.Message. |
| protobuf.Codec.CanEncode | Reports whether the value is a proto.Message. |
| protobuf.Codec.Decode | Merges the decoded message into the target, keeping fields the body doesn't set. Fails with protobuf.ErrNotMessage for a target that isn't a proto.Message. |
| protobuf.Codec.Encode | Writes the message's protobuf encoding. Fails with protobuf.ErrNotMessage for a value that isn't a proto.Message. |
| protobuf.JSONCodec | The codec module's protobuf.JSONCodec, under its httpnegotiation name. The proto3 JSON codec for application/json, on protojson, at order 20. Takes proto messages that implement neither json.Marshaler nor json.Unmarshaler, and passes every other value on to JSON. |
| protobuf.JSONCodec.MediaTypes | Returns application/json. |
| protobuf.JSONCodec.ContentType | Returns application/json; charset=utf-8. |
| protobuf.JSONCodec.Order | Returns 20. |
| protobuf.JSONCodec.CanDecode | Reports whether the target is a proto.Message that isn't a json.Unmarshaler. |
| protobuf.JSONCodec.CanEncode | Reports whether the value is a proto.Message that isn't a json.Marshaler. |
| protobuf.JSONCodec.Decode | Merges the decoded message into the target, keeping fields the body doesn't set and discarding fields the message doesn't define. |
| protobuf.JSONCodec.Encode | Writes the message's proto3 JSON encoding. |
| protobuf.Module | Plugs protobuf.Codec and protobuf.JSONCodec into CodecGroup. |
| protobuf.ErrNotMessage | The codec module's protobuf.ErrNotMessage, the same value, so errors.Is matches either name. A value given to a protobuf codec's Decode or Encode that isn't a proto.Message, as when a REST client gets a protobuf response for a result that isn't one. Carries the value's type. |

## Usage

### Orders

A codec takes its place in every chain from its order, lowest first, 0 when it declares none. Ordered replaces a codec's order. Two codecs of equal order whose claims overlap, the same media type or a type range and a type within it, fail startup with ErrDuplicateMediaType naming both; equal orders on claims that don't overlap are placed by the media type each writes, then by the first it claims. So which codec decodes a body or answers an open Accept never depends on the order fx delivers the group.

| Codec | Order |
|-------|-------|
| A codec declaring no order | 0 |
| protobuf.Codec | 10 |
| protobuf.JSONCodec | 20 |
| JSON | 100 |
| Text | 100 |

A codec an app writes without an order lands ahead of the shipped ones, so it takes over a type it claims for the values it can take.

### Binding

A request body is decoded by the chain of codecs claiming its Content-Type's media type, exactly or through a type range, ignoring case and parameters such as charset. The first codec that can decode into the target decodes it. A request without a body, or without a well-formed Content-Type, is never claimed.

| Body | Result |
|------|--------|
| Claimed, and a codec in the chain takes the target | Decoded through that codec |
| Claimed, but every codec in the chain declines the target | Error matching ErrUnsupportedMediaType, 415, body unread |
| Claimed, but malformed, trailing data after a JSON value included | Error matching ErrMalformedBody, 400, wrapping the decoder's error |
| Unclaimed | Left unread, for the caller's own binding |

With Module listed, text/* is claimed, so a text body into a target without a body field is a 415. Without Module, application/json is unclaimed. A read failure that already carries a status, such as a body limit's 413, keeps it rather than becoming a 400; a limit tripped after a JSON value keeps its 413 only when whitespace alone came before it, since a stray byte read first makes the body malformed. A JSON body with anything but whitespace after its value, such as a second value, is malformed, matching ErrTrailingData too. +json types such as application/problem+json aren't claimed by JSON.

#### The body field

Text fills the first exported field tagged body, which has to be a string, a []byte or an io.ReadCloser. An io.ReadCloser field takes the request's body itself, unread, for streaming; the handler reads it. A field of any other type doesn't count:

```go
type uploadRequest struct {
	ID  string `param:"id"`
	CSV string `body:""`
}
```

### Responding

Respond offers, in chain order, each codec that can encode the value, under the media type it writes and every other exact type it claims, and picks the best match for the Accept header, honouring q-values, parameters and the type/* and */* ranges. An Accept header sent as several lines counts as one list. A media type goes to the first codec that can encode the value, so with protobuf.Module listed a plain struct asked for as application/json still goes to JSON. The response carries the codec's written media type, so protobuf asked for as application/protobuf is written as application/x-protobuf. A decode-only codec, such as Text, is never offered.

A request without an Accept header, or one leaving several media types equally acceptable, as */* does, goes to the first codec in chain order that can encode the value. Among types the client lists at equal q-value, its own listing order decides first. With the shipped orders, a proto message answered to curl is application/x-protobuf, and a plain struct is application/json; charset=utf-8.

The value is encoded in full before anything is written: a failure leaves the response untouched, for the caller to render the error. Respond with no codec that writes, or without a Negotiator on the context, fails with ErrNoCodec, a 500.

### Protobuf apps

A proto app lists protobuf.Module beside Module. Without it, a proto message's JSON goes through JSON, plain encoding/json's field-by-field encoding: snake_case names, numeric enums, timestamps as objects. Nothing fails; the JSON is just not the proto3 mapping. A message generated with a JSON plugin, carrying its own MarshalJSON and UnmarshalJSON, keeps that encoding either way, since protobuf.JSONCodec passes it on.

### Standalone

A plain net/http handler binds through a Negotiator built from the codecs it wants and responds with Respond, adapting its arguments to an Exchange:

```go
type handlerExchange struct {
	w http.ResponseWriter
	r *http.Request
}

func (x handlerExchange) Request() *http.Request        { return x.r }
func (x handlerExchange) Response() http.ResponseWriter { return x.w }

n, err := httpnegotiation.NewNegotiator(
	httpnegotiation.JSON{}, httpnegotiation.Text{},
	protobuf.Codec{}, protobuf.JSONCodec{},
)
if err != nil {
	return err
}

handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	r = r.WithContext(httpnegotiation.NewContext(r.Context(), n))

	var order Order

	if _, err := n.Bind(r, &order); err != nil {
		problems.WriteError(w, r, err)
		return
	}

	if err := httpnegotiation.Respond(handlerExchange{w: w, r: r}, http.StatusCreated, &order); err != nil {
		problems.WriteError(w, r, err)
	}
})
```

Without NewContext, Respond fails with ErrNoCodec.

### With fx

httprouter and httprestclient collect the codec group. List Module once, plus protobuf.Module for a proto app, and every router binds and answers through the codecs, and every REST client encodes and decodes through them, with no per-server or per-client wiring:

```go
app := kernel.New(kernel.Options{
	// ...
	Shared: fx.Options(
		httpserver.Module, httprouter.Module,
		httpclient.Module, httprestclient.Module,
		httpnegotiation.Module, protobuf.Module,
		api.Module,
	),
})
```

A handler binds with c.Bind and answers with Respond:

```go
func (h *OrdersHandler) create(c *echo.Context) error {
	var req ordersv1.CreateOrderRequest
	if err := c.Bind(&req); err != nil {
		return err
	}

	order, err := h.store.Create(c.Request().Context(), &req)
	if err != nil {
		return err
	}

	return httpnegotiation.Respond(c, http.StatusCreated, order)
}
```

Plug in a codec of your own with ProvideCodec:

```go
httpnegotiation.ProvideCodec(func() MsgpackCodec { return MsgpackCodec{} })
```

Place a codec you didn't write with Ordered. An app answering proto messages in JSON on an open Accept lists the protobuf codecs itself, in place of protobuf.Module:

```go
httpnegotiation.ProvideCodec(func() protobuf.Codec { return protobuf.Codec{} }),
httpnegotiation.ProvideCodec(func() httpnegotiation.Codec {
	return httpnegotiation.Ordered(5, protobuf.JSONCodec{})
}),
```
