# http/httpnegotiation

HTTP content negotiation shared by an fx app's [http/httprouter](../httprouter/README.md) routers and [http/httprestclient](../httprestclient/README.md) REST clients: request bodies decode by their Content-Type, responses encode by the request's Accept header with a JSON default, and codecs such as protobuf plug in once for the whole app.

## Configuration

httpnegotiation has no Config. Which codecs an app speaks is developer wiring: list a codec's Module, such as protobuf.Module, or plug one in with ProvideCodec.

## Exported Members

| Name | Description |
|------|-------------|
| Codec | Encodes and decodes the media types it claims, on io.Reader and io.Writer, so one codec serves routers and REST clients alike. |
| Codec.MediaTypes | The bare media types the codec claims. The first is the one it writes. |
| Codec.Decode | Decodes a body read from a reader into a target. |
| Codec.Encode | Encodes a value to a writer. |
| Codec.Supports | Reports whether the codec can decode into a value or encode it. A body whose codec doesn't support its target fails with ErrUnsupportedMediaType, and a codec that doesn't support a response value isn't offered for it. |
| JSON | The built-in codec for application/json, on encoding/json. Every Negotiator has it. Supports any value, and calls a type's json.Marshaler and json.Unmarshaler methods. |
| JSON.MediaTypes | Returns application/json. |
| JSON.Decode | Decodes one JSON value, merging into what the target already holds. |
| JSON.Encode | Writes the value as JSON, followed by a newline. |
| JSON.Supports | Reports true for any value. |
| Negotiator | Binds request bodies and encodes responses through the built-in JSON codec and text binder and the codecs it's built with. The zero Negotiator has the built-in ones alone. Safe for concurrent use. |
| NewNegotiator | Returns a Negotiator with the built-in codecs and the given ones, leaving out a nil codec, a nil pointer behind one, or one claiming no media type. Fails with ErrDuplicateMediaType, naming the media type, when two codecs claim the same one, application/json included. |
| Negotiator.Codecs | The codecs the Negotiator was built with, without the built-in ones or a nil codec, sorted by the media type each writes. |
| Negotiator.Claims | Reports whether Bind would decode a request's body into a target, without reading it. |
| Negotiator.Bind | Decodes a request's body into a target when a codec or the text binder claims it, and reports whether one did. An unclaimed body is left unread. |
| Exchange | A request and the response answering it: Request() *http.Request and Response() http.ResponseWriter. *echo.Context satisfies it. |
| Respond | Encodes a value in the codec best matching the request's Accept header, among those able to encode it, and writes it with a status and the codec's media type. Negotiates through the Negotiator on the request's context, or the built-in codecs alone. |
| NewContext | Returns a copy of a context carrying a Negotiator, for Respond. |
| FromContext | Returns the Negotiator a context carries, reporting false when it carries none. |
| CodecGroup | The fx group tag codecs plug in through: group:"httpnegotiation:codec". httprouter and httprestclient collect it. |
| ProvideCodec | Plugs the codec a constructor builds from the graph into CodecGroup. A constructor returning a nil Codec plugs in nothing. |
| ErrMalformedBody | A request body its codec couldn't decode. Carries StatusCode 400 and wraps the decoder's error. |
| ErrUnsupportedMediaType | A request body whose codec doesn't support the target it's bound into. Carries StatusCode 415 and the media type. |
| ErrNotAcceptable | A request whose Accept header matches no codec able to encode the response, or can't be parsed. Carries StatusCode 406 and the Accept header. |
| ErrDuplicateMediaType | Two codecs claiming the same media type, a built-in one included. Carries the media type. |
| protobuf.Codec | The protobuf codec. Decodes application/x-protobuf, application/protobuf and application/vnd.google.protobuf, writes application/x-protobuf, and supports proto.Message values only. |
| protobuf.Codec.MediaTypes | Returns the three protobuf media types, application/x-protobuf first. |
| protobuf.Codec.Decode | Merges the decoded message into the target, keeping fields the body doesn't set. Fails with protobuf.ErrNotMessage for a target that isn't a proto.Message. |
| protobuf.Codec.Encode | Writes the message's protobuf encoding. Fails with protobuf.ErrNotMessage for a value that isn't a proto.Message. |
| protobuf.Codec.Supports | Reports whether the value is a proto.Message. |
| protobuf.Module | Plugs protobuf.Codec into CodecGroup, for every router and REST client in the app. |
| protobuf.ErrNotMessage | A value given to protobuf.Codec's Decode or Encode that isn't a proto.Message, as when a REST client gets a protobuf response for a result that isn't one. Carries the value's type. |

## Usage

### Binding

A request body is decoded by the codec claiming its Content-Type's media type, matched exactly and ignoring case and parameters such as charset. application/json is always claimed. A request without a body, or without a well-formed Content-Type, is never claimed.

| Body | Bound into a target | Result |
|------|---------------------|--------|
| Claimed by a codec supporting the target | Any | Decoded through the codec |
| Claimed by a codec not supporting the target | Any | ErrUnsupportedMediaType, 415 |
| Claimed, but malformed | Any | ErrMalformedBody, 400, wrapping the decoder's error |
| text/*, claimed by no codec | A struct with a body field | Copied into the body field |
| text/*, claimed by no codec | Anything else | Unclaimed, unread |
| Anything else | Any | Unclaimed, unread |

A read failure that already carries a status, such as a body limit's 413, keeps it rather than becoming a 400. +json types such as application/problem+json aren't claimed by JSON: Echo doesn't bind them either.

#### The body field

The text binder fills the first exported field tagged body, which has to be a string, a []byte or an io.ReadCloser. An io.ReadCloser field takes the request's body itself, unread, for streaming; the handler reads it. A field of any other type doesn't count, so the body is left unclaimed:

```go
type uploadRequest struct {
	ID  string `param:"id"`
	CSV string `body:""`
}
```

### Responding

Respond offers the media types of the codecs able to encode the value, JSON first and the rest sorted, and picks the best match for the Accept header, honouring q-values and the type/* and */* ranges. JSON first means a request without an Accept header, or one matching every type equally as */* and browsers' headers do, gets JSON whatever codecs are plugged in. A codec that can't encode the value isn't offered, so a client accepting application/x-protobuf, application/json;q=0.9 gets JSON for a plain struct rather than a failure. The response carries the codec's first media type, so protobuf asked for as application/protobuf is written as application/x-protobuf.

The value is encoded in full before anything is written: an ErrNotAcceptable or an encoding failure leaves the response untouched, for the caller to render the error. JSON responses go through encoding/json, so a protobuf message answered in JSON uses its own MarshalJSON when it has one, as messages generated with a JSON plugin such as mfridman/go-json do. A message without one, such as a well-known type or plain protoc-gen-go output, is encoded field by field, which isn't the proto3 JSON mapping.

Respond finds the Negotiator on the request's context. A handler that replaces the request's context with one not derived from it loses it and answers with the built-in codecs alone, so a protobuf-only Accept gets a 406.

### Standalone

A plain net/http handler binds through a Negotiator and responds with Respond, adapting its arguments to an Exchange:

```go
type handlerExchange struct {
	w http.ResponseWriter
	r *http.Request
}

func (x handlerExchange) Request() *http.Request        { return x.r }
func (x handlerExchange) Response() http.ResponseWriter { return x.w }

n, err := httpnegotiation.NewNegotiator(protobuf.Codec{})
if err != nil {
	return err
}

handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	var order Order

	if _, err := n.Bind(r, &order); err != nil {
		fail(w, err) // the error's StatusCode, or 500
		return
	}

	r = r.WithContext(httpnegotiation.NewContext(r.Context(), n))

	if err := httpnegotiation.Respond(handlerExchange{w: w, r: r}, http.StatusCreated, &order); err != nil {
		fail(w, err)
	}
})
```

Without NewContext, Respond negotiates among the built-in codecs alone.

### With fx

httprouter collects the codec group from 0.4.0, and httprestclient from 0.2.0. List protobuf.Module once, beside them, and every router binds and answers protobuf, and every REST client encodes and decodes it, with no per-server or per-client wiring:

```go
app := kernel.New(kernel.Options{
	// ...
	Shared: fx.Options(
		httpserver.Module, httprouter.Module,
		httpclient.Module, httprestclient.Module,
		protobuf.Module,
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

Plug in a codec of your own with ProvideCodec. A codec claiming a media type another already claims, application/json included, fails startup with ErrDuplicateMediaType:

```go
httpnegotiation.ProvideCodec(func() MsgpackCodec { return MsgpackCodec{} })
```
