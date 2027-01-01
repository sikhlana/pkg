package httpnegotiation

import (
	"bytes"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"

	"github.com/elnormous/contenttype"

	"go.saifmahmud.name/pkg/codec"
)

// offerCapacity is how many offers negotiate holds without allocating.
const offerCapacity = 16

// Negotiator binds request bodies by their Content-Type and encodes responses by the request's Accept header,
// through the codecs it's built with. The zero Negotiator has none: it binds nothing and can't respond. It's safe for
// concurrent use.
type Negotiator struct {
	chain  codec.Chain
	offers []offer
}

// offer is a media type a response can be encoded in, its name as the codec gives it, and the codec it belongs to,
// with the codec's index in the chain order.
type offer struct {
	mediaType contenttype.MediaType
	name      string
	codec     Codec
	index     int
}

// NewNegotiator returns a Negotiator with the given codecs, leaving out a nil codec, a nil pointer behind one, either
// wrapped by Ordered, or one claiming no media type. Codecs are placed by their order, lowest first; codecs of equal
// order are placed by the media type they write, or the first they claim when they write none, then by the first they
// claim. It fails with ErrDuplicateMediaType, naming the media type and both codecs, when two codecs of equal order
// claim overlapping media types: the same one, or a type range and a type within it, and with ErrInvalidMediaType,
// naming the claim and the codec, when a codec claims a media type that doesn't parse as type/subtype, carries
// parameters, or has * as its type.
func NewNegotiator(codecs ...Codec) (*Negotiator, error) {
	chain, err := codec.NewChain(codecs...)
	if err != nil {
		return nil, err
	}

	n := &Negotiator{chain: chain}
	i := 0

	for c, claims := range chain.All() {
		n.offers = append(n.offers, offersOf(c, claims, i)...)
		i++
	}

	return n, nil
}

// offersOf returns the offers of c, at index i in the chain order with the given claims: its written media type,
// parameters included, then every other exact media type it claims. A codec that writes nothing offers nothing.
func offersOf(c Codec, claims []string, i int) []offer {
	contentType := c.ContentType()

	if contentType == "" {
		return nil
	}

	written := contenttype.NewMediaType(contentType)
	offers := []offer{{mediaType: written, name: contentType, codec: c, index: i}}

	for _, claim := range claims {
		if strings.HasSuffix(claim, "/*") || claim == written.MIME() {
			continue
		}

		offers = append(offers, offer{mediaType: contenttype.NewMediaType(claim), name: claim, codec: c, index: i})
	}

	return offers
}

// Codecs returns the codecs the Negotiator was built with, without a nil codec, in chain order.
func (n *Negotiator) Codecs() []Codec {
	return n.chain.Codecs()
}

// Claims reports whether a codec claims r's Content-Type's media type, so Bind would decode r's body or fail it as
// unsupported rather than leave it to the caller. A request without a body, or with a missing or malformed
// Content-Type, isn't claimed. Claims doesn't read the body.
func (n *Negotiator) Claims(r *http.Request) bool {
	mediaType, ok := bodyMediaType(r)

	if !ok {
		return false
	}

	return n.chain.Claimed(mediaType)
}

// Bind decodes r's body into target when it's claimed, as Claims reports, and reports whether it was. The first codec
// in the chain claiming the body's media type that can decode into target decodes it. A body no claiming codec can
// decode into target fails with an *Error matching ErrUnsupportedMediaType, unread, and one its codec can't decode
// with an *Error matching ErrMalformedBody and the decoder's error; a read failure that carries its own status, as a
// body limit's does, keeps it. An unclaimed body is left unread for the caller's own binding.
func (n *Negotiator) Bind(r *http.Request, target any) (bool, error) {
	mediaType, ok := bodyMediaType(r)

	if !ok {
		return false, nil
	}

	c, claimed := n.chain.Decoder(mediaType, target)

	switch {
	case !claimed:
		return false, nil
	case c == nil:
		return true, &Error{Err: ErrUnsupportedMediaType, MediaType: mediaType, Types: n.chain.Supported(target)}
	}

	if err := c.Decode(r.Body, target); err != nil {
		return true, bodyError(mediaType, err)
	}

	return true, nil
}

// bodyMediaType returns the bare media type of r's Content-Type, reporting false when r has no body or its
// Content-Type is missing or malformed.
func bodyMediaType(r *http.Request) (string, bool) {
	if r.Body == nil || r.Body == http.NoBody || r.ContentLength == 0 {
		return "", false
	}

	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return "", false
	}

	return mediaType, true
}

// bodyError returns the failure of a request body that couldn't be read or decoded: an *Error matching
// ErrMalformedBody, unless err already carries a status.
func bodyError(mediaType string, err error) error {
	if _, ok := errors.AsType[interface {
		error
		StatusCode() int
	}](err); ok {
		return fmt.Errorf("decoding %s body: %w", mediaType, err)
	}

	return &Error{Err: ErrMalformedBody, MediaType: mediaType, Cause: err}
}

// respond encodes v in the codec negotiated for x's request, then writes the codec's media type, code and the
// encoding to x's response. Nothing is written when negotiation or encoding fails.
func (n *Negotiator) respond(x Exchange, code int, v any) error {
	if len(n.offers) == 0 {
		return ErrNoCodec
	}

	c, err := n.negotiate(x.Request(), v)
	if err != nil {
		return err
	}

	contentType := c.ContentType()

	var buf bytes.Buffer

	if err = c.Encode(&buf, v); err != nil {
		return fmt.Errorf("encoding %s response: %w", contentType, err)
	}

	w := x.Response()
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(code)

	if _, err = buf.WriteTo(w); err != nil {
		return fmt.Errorf("writing %s response: %w", contentType, err)
	}

	return nil
}

// negotiate returns the codec whose offer best matches r's Accept header among those that can encode v. Offers are
// filtered by the codecs that can encode v before each media type is kept once, in chain order, so a media type goes
// to the first codec that can encode v, and an absent Accept, or one leaving a tie, goes to the first such codec.
func (n *Negotiator) negotiate(r *http.Request, v any) (Codec, error) {
	var (
		typesBuf  [offerCapacity]contenttype.MediaType
		offersBuf [offerCapacity]int
	)

	available, picked := typesBuf[:0], offersBuf[:0]
	last, able := -1, false

	for i, o := range n.offers {
		if o.index != last {
			last, able = o.index, o.codec.CanEncode(v)
		}

		if able && !offered(available, o.mediaType) {
			available = append(available, o.mediaType)
			picked = append(picked, i)
		}
	}

	lines := r.Header.Values("Accept")

	if len(lines) == 0 && len(picked) > 0 {
		return n.offers[picked[0]].codec, nil
	}

	// The lines of a list header are one list (RFC 9110, 5.3), and contenttype reads only the first of a request's.
	accept := strings.Join(lines, ", ")

	accepted, _, err := contenttype.GetAcceptableMediaTypeFromHeader(accept, available)
	if err != nil {
		return nil, n.notAcceptable(accept, picked, err)
	}

	for i, mt := range available {
		if mt.Type == accepted.Type && mt.Subtype == accepted.Subtype {
			return n.offers[picked[i]].codec, nil
		}
	}

	return nil, n.notAcceptable(accept, picked, nil)
}

// offered reports whether available holds mt's type and subtype.
func offered(available []contenttype.MediaType, mt contenttype.MediaType) bool {
	for _, a := range available {
		if a.Type == mt.Type && a.Subtype == mt.Subtype {
			return true
		}
	}

	return false
}

// notAcceptable returns the failure of a request whose Accept header, accept, matched none of the picked offers,
// carrying contenttype's error when the header couldn't be parsed.
func (n *Negotiator) notAcceptable(accept string, picked []int, err error) error {
	types := make([]string, 0, len(picked))

	for _, i := range picked {
		types = append(types, n.offers[i].name)
	}

	if errors.Is(err, contenttype.ErrNoAcceptableTypeFound) {
		err = nil
	}

	return &Error{Err: ErrNotAcceptable, MediaType: accept, Types: types, Cause: err}
}
