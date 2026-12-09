# codec

Encodes and decodes values by media type through ordered chains of codecs, independent of any transport, so HTTP negotiation, broadcasts and message payloads share one set of codecs and one set of chain rules. Ships the standard JSON codec, and the binary protobuf and protojson codecs in the protobuf package.

## Configuration

None. `codec` is a set of interfaces, plain types and one constructor, with nothing for an operator to set.

## Exported Members

| Name | Description |
|------|-------------|
| Codec | Encodes and decodes the media types it claims, on io.Reader and io.Writer, so one codec serves any transport. A Codec that isn't an OrderedCodec counts as order 0. |
| Codec.MediaTypes | The bare media types the codec decodes, each exact (application/json) or a type range (text/*), without parameters. The first is the one a caller lists when it asks for this codec's encoding. A codec claiming none is left out of a chain. |
| Codec.ContentType | The media type the codec writes, parameters included. Empty means decode-only: never chosen to encode. |
| Codec.CanDecode | Reports whether the codec can decode into a target, before the body is read, so a codec that declines leaves the body whole for the next. |
| Codec.CanEncode | Reports whether the codec can encode a value. A codec that can't isn't chosen for it. |
| Codec.Decode | Decodes a body read from a reader into a target. |
| Codec.Encode | Encodes a value to a writer. |
| OrderedCodec | A Codec with Order() int, declaring its place in every chain it joins, lowest first. |
| Ordered | Returns a codec at an order, replacing any order it declares, so an app can place a codec it didn't write. Given its own result, it replaces the order rather than nesting. |
| Unwrap | Returns the codec Ordered wrapped, or the codec itself when Ordered didn't return it, so a caller can name the codec it's reporting on. |
| JSON | The standard codec for application/json, on encoding/json, at order 100. Writes application/json; charset=utf-8, takes any value, and calls a type's json.Marshaler and json.Unmarshaler methods. |
| JSON.MediaTypes | Returns application/json. |
| JSON.ContentType | Returns application/json; charset=utf-8. |
| JSON.Order | Returns 100. |
| JSON.CanDecode | Reports true for any target. |
| JSON.CanEncode | Reports true for any value. |
| JSON.Decode | Decodes one JSON value, merging into what the target already holds, then reads the body to its end, so it blocks on a body kept open after a complete value until the body ends or its reader fails. Fails with ErrTrailingData at the first byte after the value that isn't JSON whitespace, and returns an error the reader gives after the value unchanged. |
| JSON.Encode | Writes the value as JSON, followed by a newline. |
| Chain | Codecs in the order they're asked: lowest order first, then by the media type each writes, or the first it claims when it writes none, then by the first it claims. Never changes once built, so it's safe for concurrent use and to copy. The zero Chain has no codecs. |
| NewChain | Returns a Chain of the given codecs, leaving out a nil codec, a nil pointer, func, map, slice or channel behind one, either wrapped by Ordered, and one claiming no media type. Lowercases claims and keeps each once. Fails with ErrDuplicateMediaType when two codecs of equal order claim overlapping media types, and with ErrInvalidMediaType for a claim no content type could match. |
| Chain.Codecs | The chain's codecs in chain order, Ordered wrappers included. |
| Chain.All | Yields each codec in chain order with its normalised claims. The yielded slices are the chain's own and must not be modified. |
| Chain.Claimed | Reports whether any codec claims a bare media type, exactly or through its type's range, matched without case, without asking any codec about a target. |
| Chain.Decoder | Returns the first codec claiming a bare media type, exactly or through its type's range, that can decode into a target, and reports whether any codec claims the media type at all. Matched without case. |
| Chain.Encoder | Returns the first codec that writes a media type and can encode a value, reporting false when none can. |
| Chain.Supported | The media types claimed by the codecs that can decode into a target, in chain order, each once. Empty, never nil, when none can. |
| ErrDuplicateMediaType | Two codecs of equal order claiming overlapping media types. Carries the media type and both codecs. |
| ErrInvalidMediaType | A codec claiming a media type no content type could match: one that doesn't parse as type/subtype, carries parameters, or has * as its type. Carries the claim and the codec. |
| ErrTrailingData | A JSON body with more than whitespace after its value: a second value, a stray byte or an unterminated tail. Carries the offset of the first byte after the value that isn't JSON whitespace, where the stray data starts, never the body. |
| protobuf.Codec | The binary protobuf codec, at order 10. Decodes application/x-protobuf, application/protobuf and application/vnd.google.protobuf, writes application/x-protobuf, and takes proto.Message values only. |
| protobuf.Codec.MediaTypes | Returns the three protobuf media types, application/x-protobuf first. |
| protobuf.Codec.ContentType | Returns application/x-protobuf. |
| protobuf.Codec.Order | Returns 10. |
| protobuf.Codec.CanDecode | Reports whether the target is a proto.Message. |
| protobuf.Codec.CanEncode | Reports whether the value is a proto.Message. |
| protobuf.Codec.Decode | Merges the decoded message into the target, keeping fields the body doesn't set. Fails with protobuf.ErrNotMessage for a target that isn't a proto.Message. |
| protobuf.Codec.Encode | Writes the message's protobuf encoding. Fails with protobuf.ErrNotMessage for a value that isn't a proto.Message. |
| protobuf.JSONCodec | The proto3 JSON codec for application/json, on protojson, at order 20. Takes proto messages that implement neither json.Marshaler nor json.Unmarshaler, and leaves every other value to JSON. |
| protobuf.JSONCodec.MediaTypes | Returns application/json. |
| protobuf.JSONCodec.ContentType | Returns application/json; charset=utf-8. |
| protobuf.JSONCodec.Order | Returns 20. |
| protobuf.JSONCodec.CanDecode | Reports whether the target is a proto.Message that isn't a json.Unmarshaler. |
| protobuf.JSONCodec.CanEncode | Reports whether the value is a proto.Message that isn't a json.Marshaler. |
| protobuf.JSONCodec.Decode | Merges the decoded message into the target, keeping fields the body doesn't set and discarding fields the message doesn't define. Fails with protobuf.ErrNotMessage for a target that isn't a proto.Message. |
| protobuf.JSONCodec.Encode | Writes the message's proto3 JSON encoding. Fails with protobuf.ErrNotMessage for a value that isn't a proto.Message. |
| protobuf.ErrNotMessage | A value given to a protobuf codec's Decode or Encode that isn't a proto.Message. Carries the value's type. |

## Usage

### Standalone

Build a chain once from the codecs a payload may use. The order they're given in never matters: each codec's order, then the media type it writes, then the first it claims, places it.

```go
chain, err := codec.NewChain(codec.JSON{}, protobuf.Codec{}, protobuf.JSONCodec{})
if err != nil {
	return err
}
```

To encode, ask the chain for the first codec that can take the value, and send the content type it writes beside the payload:

```go
c, ok := chain.Encoder(event)
if !ok {
	return fmt.Errorf("no codec encodes %T", event)
}

var buf bytes.Buffer

if err := c.Encode(&buf, event); err != nil {
	return err
}

msg := Message{ContentType: c.ContentType(), Body: buf.Bytes()}
```

A proto message is encoded as application/x-protobuf; any other value falls through to JSON.

To decode, parse the content type once with mime.ParseMediaType and ask the chain by the bare media type. A content type that doesn't parse is unclaimed, as is one no codec claims:

```go
mediaType, _, err := mime.ParseMediaType(msg.ContentType)
if err != nil {
	return ErrUnclaimed
}

c, claimed := chain.Decoder(mediaType, &event)

switch {
case !claimed:
	return ErrUnclaimed
case c == nil:
	return fmt.Errorf("%s can't decode into %T; it decodes from %v", mediaType, &event, chain.Supported(&event))
}

return c.Decode(bytes.NewReader(msg.Body), &event)
```

### With fx

Nothing to wire: `codec` has no Module. Each consumer owns its own codec group and builds its chain from it, so plugging a codec into one transport never changes another's wire format. [http/httpnegotiation](../http/httpnegotiation/README.md) collects its codecs through httpnegotiation.CodecGroup.
