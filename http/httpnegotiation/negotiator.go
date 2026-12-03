package httpnegotiation

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"

	"github.com/elnormous/contenttype"
)

// Negotiator binds request bodies by their Content-Type and encodes responses by the request's Accept header,
// through the built-in JSON codec and text binder and the codecs it's built with. The zero Negotiator has the
// built-in ones alone. It's safe for concurrent use.
type Negotiator struct {
	codecs []Codec
	byType map[string]Codec
	offers []offer
}

// offer is a media type a response can be encoded in, and the codec that encodes it.
type offer struct {
	mediaType contenttype.MediaType
	codec     Codec
}

// NewNegotiator returns a Negotiator with the built-in codecs and the given ones, leaving out a nil codec, a nil
// pointer behind one, or one claiming no media type. It fails with ErrDuplicateMediaType, naming the media type, when
// two codecs claim the same one, application/json included.
func NewNegotiator(codecs ...Codec) (*Negotiator, error) {
	n := &Negotiator{byType: map[string]Codec{}}

	for _, c := range codecs {
		if isNil(c) || len(c.MediaTypes()) == 0 {
			continue
		}

		for _, mt := range c.MediaTypes() {
			mt = strings.ToLower(mt)

			if _, ok := n.byType[mt]; ok || mt == mediaTypeJSON {
				return nil, fmt.Errorf("%w: %q", ErrDuplicateMediaType, mt)
			}

			n.byType[mt] = c
			n.offers = append(n.offers, offer{mediaType: contenttype.NewMediaType(mt), codec: c})
		}

		n.codecs = append(n.codecs, c)
	}

	slices.SortFunc(n.codecs, func(a, b Codec) int {
		return strings.Compare(strings.ToLower(a.MediaTypes()[0]), strings.ToLower(b.MediaTypes()[0]))
	})

	slices.SortFunc(n.offers, func(a, b offer) int {
		return strings.Compare(a.mediaType.MIME(), b.mediaType.MIME())
	})

	return n, nil
}

// Codecs returns the codecs the Negotiator was built with, without the built-in ones or a nil codec, sorted by the
// media type each writes.
func (n *Negotiator) Codecs() []Codec {
	return slices.Clone(n.codecs)
}

// Claims reports whether Bind would decode r's body into target: a codec claims its Content-Type's media type, or
// the text binder claims a text/* one for a target with a body field. A request without a body, or with a missing
// or malformed Content-Type, isn't claimed. Claims doesn't read the body.
func (n *Negotiator) Claims(r *http.Request, target any) bool {
	mediaType, ok := bodyMediaType(r)

	if !ok {
		return false
	}

	if n.codec(mediaType) != nil {
		return true
	}

	_, ok = textBodyField(mediaType, target)

	return ok
}

// Bind decodes r's body into target when it's claimed, as Claims reports, and reports whether it was. A body whose
// codec doesn't support target fails with ErrUnsupportedMediaType, and one it can't decode with ErrMalformedBody,
// wrapping the decoder's error; a read failure that carries its own status, as a body limit's does, keeps it. An
// unclaimed body is left unread for the caller's own binding.
func (n *Negotiator) Bind(r *http.Request, target any) (bool, error) {
	mediaType, ok := bodyMediaType(r)

	if !ok {
		return false, nil
	}

	if c := n.codec(mediaType); c != nil {
		return true, decode(c, mediaType, r.Body, target)
	}

	if field, isText := textBodyField(mediaType, target); isText {
		return true, bindText(r.Body, field)
	}

	return false, nil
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

// decode decodes body into target through c, which claims mediaType.
func decode(c Codec, mediaType string, body io.Reader, target any) error {
	if !c.Supports(target) {
		return fmt.Errorf("%w: %q", ErrUnsupportedMediaType, mediaType)
	}

	if err := c.Decode(body, target); err != nil {
		return bodyError(fmt.Errorf("decoding %s body: %w", mediaType, err))
	}

	return nil
}

// codec returns the codec claiming mediaType, or nil.
func (n *Negotiator) codec(mediaType string) Codec {
	if mediaType == mediaTypeJSON {
		return JSON{}
	}

	return n.byType[mediaType]
}

// bodyError wraps a failure reading or decoding a request body in ErrMalformedBody, unless it already carries a
// status.
func bodyError(err error) error {
	if _, ok := errors.AsType[interface {
		error
		StatusCode() int
	}](err); ok {
		return err
	}

	return fmt.Errorf("%w: %w", ErrMalformedBody, err)
}

// respond encodes v in the codec negotiated for x's request, then writes the codec's media type, code and the
// encoding to x's response. Nothing is written when negotiation or encoding fails.
func (n *Negotiator) respond(x Exchange, code int, v any) error {
	c, err := n.negotiate(x.Request(), v)
	if err != nil {
		return err
	}

	mediaType := c.MediaTypes()[0]

	var buf bytes.Buffer

	if err = c.Encode(&buf, v); err != nil {
		return fmt.Errorf("encoding %s response: %w", mediaType, err)
	}

	w := x.Response()
	w.Header().Set("Content-Type", mediaType)
	w.WriteHeader(code)

	if _, err = buf.WriteTo(w); err != nil {
		return fmt.Errorf("writing %s response: %w", mediaType, err)
	}

	return nil
}

// negotiate returns the codec whose media type best matches r's Accept header among those supporting v, offering
// JSON first, so an absent Accept, or one matching every type equally, gets JSON.
func (n *Negotiator) negotiate(r *http.Request, v any) (Codec, error) {
	available := make([]contenttype.MediaType, 1, len(n.offers)+1)
	codecs := make([]Codec, 1, len(n.offers)+1)

	// encoding/json always writes UTF-8, so JSON matches an Accept asking for that charset too.
	available[0] = contenttype.MediaType{
		Type:       "application",
		Subtype:    "json",
		Parameters: contenttype.Parameters{"charset": "utf-8"},
	}
	codecs[0] = JSON{}

	for _, o := range n.offers {
		if o.codec.Supports(v) {
			available = append(available, o.mediaType)
			codecs = append(codecs, o.codec)
		}
	}

	accepted, _, err := contenttype.GetAcceptableMediaType(r, available)

	switch {
	case errors.Is(err, contenttype.ErrNoAcceptableTypeFound):
		return nil, fmt.Errorf("%w: %q", ErrNotAcceptable, r.Header.Get("Accept"))
	case err != nil:
		return nil, fmt.Errorf("%w: %q: %w", ErrNotAcceptable, r.Header.Get("Accept"), err)
	}

	for i, mt := range available {
		if mt.Type == accepted.Type && mt.Subtype == accepted.Subtype {
			return codecs[i], nil
		}
	}

	return nil, fmt.Errorf("%w: %q", ErrNotAcceptable, r.Header.Get("Accept"))
}
