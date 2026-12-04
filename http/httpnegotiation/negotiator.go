package httpnegotiation

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"slices"
	"strings"

	"github.com/elnormous/contenttype"
)

// offerCapacity is how many offers negotiate holds without allocating.
const offerCapacity = 16

// Negotiator binds request bodies by their Content-Type and encodes responses by the request's Accept header,
// through the codecs it's built with. The zero Negotiator has none: it binds nothing and can't respond. It's safe for
// concurrent use.
type Negotiator struct {
	codecs []Codec
	claims [][]string
	exact  map[string][]int
	ranges map[string][]int
	offers []offer
}

// offer is a media type a response can be encoded in, its name as the codec gives it, and the codec's index in the
// chain order.
type offer struct {
	mediaType contenttype.MediaType
	name      string
	codec     int
}

// entry is a codec being placed in the chain order.
type entry struct {
	codec  Codec
	claims []string
	order  int
	key    string
}

// NewNegotiator returns a Negotiator with the given codecs, leaving out a nil codec, a nil pointer behind one, either
// wrapped by Ordered, or one claiming no media type. Codecs are placed by their order, lowest first; codecs of equal
// order are placed by the media type they write, or the first they claim when they write none. It fails with
// ErrDuplicateMediaType, naming the media type and both codecs, when two codecs of equal order claim overlapping media
// types: the same one, or a type range and a type within it, and with ErrInvalidMediaType, naming the claim and the
// codec, when a codec claims a media type that doesn't parse as type/subtype, carries parameters, or has * as its type.
func NewNegotiator(codecs ...Codec) (*Negotiator, error) {
	entries := make([]entry, 0, len(codecs))

	for _, c := range codecs {
		if absent(c) {
			continue
		}

		claims, err := claimsOf(c)
		if err != nil {
			return nil, err
		}

		if len(claims) == 0 {
			continue
		}

		key := strings.ToLower(c.ContentType())

		if key == "" {
			key = claims[0]
		}

		entries = append(entries, entry{codec: c, claims: claims, order: orderOf(c), key: key})
	}

	slices.SortStableFunc(entries, func(a, b entry) int {
		return cmp.Or(cmp.Compare(a.order, b.order), strings.Compare(a.key, b.key))
	})

	if err := checkOverlaps(entries); err != nil {
		return nil, err
	}

	n := &Negotiator{exact: map[string][]int{}, ranges: map[string][]int{}}

	for i, e := range entries {
		n.codecs = append(n.codecs, e.codec)
		n.claims = append(n.claims, e.claims)

		for _, claim := range e.claims {
			if t, ok := rangeType(claim); ok {
				n.ranges[t] = append(n.ranges[t], i)
			} else {
				n.exact[claim] = append(n.exact[claim], i)
			}
		}

		n.offers = append(n.offers, offersOf(e, i)...)
	}

	return n, nil
}

// claimsOf returns the media types c claims, lowercased, each once. It fails with ErrInvalidMediaType for a claim a
// body could never match: one that doesn't parse as type/subtype, carries parameters, or has * as its type.
// mime.ParseMediaType accepts a value without a slash, so that's checked too.
func claimsOf(c Codec) ([]string, error) {
	var claims []string

	for _, claim := range c.MediaTypes() {
		mt, params, err := mime.ParseMediaType(claim)

		if err != nil || len(params) > 0 || !strings.Contains(mt, "/") || strings.HasPrefix(mt, "*/") {
			return nil, fmt.Errorf("%w: %q claimed by %T", ErrInvalidMediaType, claim, unwrap(c))
		}

		if !slices.Contains(claims, mt) {
			claims = append(claims, mt)
		}
	}

	return claims, nil
}

// rangeType returns the type of a type range claim such as text/*, reporting false for an exact claim.
func rangeType(claim string) (string, bool) {
	return strings.CutSuffix(claim, "/*")
}

// checkOverlaps fails with ErrDuplicateMediaType when two entries of equal order, which entries holds sorted by order,
// claim overlapping media types.
func checkOverlaps(entries []entry) error {
	for i, a := range entries {
		for _, b := range entries[i+1:] {
			if b.order != a.order {
				break
			}

			if mt, ok := overlap(a.claims, b.claims); ok {
				return fmt.Errorf(
					"%w: %q claimed by %T and %T at order %d",
					ErrDuplicateMediaType, mt, unwrap(a.codec), unwrap(b.codec), a.order,
				)
			}
		}
	}

	return nil
}

// overlap returns a media type both a and b claim, the exact one when a type range covers it.
func overlap(a, b []string) (string, bool) {
	for _, x := range a {
		for _, y := range b {
			switch {
			case x == y:
				return x, true
			case covers(x, y):
				return y, true
			case covers(y, x):
				return x, true
			}
		}
	}

	return "", false
}

// covers reports whether claim is a type range covering the exact media type mt.
func covers(claim, mt string) bool {
	t, ok := rangeType(claim)

	return ok && strings.HasPrefix(mt, t+"/")
}

// offersOf returns e's offers, for a codec at index i in the chain order: its written media type, parameters
// included, then every other exact media type it claims. A codec that writes nothing offers nothing.
func offersOf(e entry, i int) []offer {
	contentType := e.codec.ContentType()

	if contentType == "" {
		return nil
	}

	written := contenttype.NewMediaType(contentType)
	offers := []offer{{mediaType: written, name: contentType, codec: i}}

	for _, claim := range e.claims {
		if _, isRange := rangeType(claim); isRange || claim == written.MIME() {
			continue
		}

		offers = append(offers, offer{mediaType: contenttype.NewMediaType(claim), name: claim, codec: i})
	}

	return offers
}

// Codecs returns the codecs the Negotiator was built with, without a nil codec, in chain order.
func (n *Negotiator) Codecs() []Codec {
	return slices.Clone(n.codecs)
}

// Claims reports whether a codec claims r's Content-Type's media type, so Bind would decode r's body or fail it as
// unsupported rather than leave it to the caller. A request without a body, or with a missing or malformed
// Content-Type, isn't claimed. Claims doesn't read the body.
func (n *Negotiator) Claims(r *http.Request) bool {
	mediaType, ok := bodyMediaType(r)

	if !ok {
		return false
	}

	exact, ranged := n.chains(mediaType)

	return len(exact) > 0 || len(ranged) > 0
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

	c, claimed := n.decoder(mediaType, target)

	switch {
	case !claimed:
		return false, nil
	case c == nil:
		return true, &Error{Err: ErrUnsupportedMediaType, MediaType: mediaType, Types: n.supported(target)}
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

// chains returns the indexes of the codecs claiming mediaType exactly and through its type's range, each in chain
// order.
func (n *Negotiator) chains(mediaType string) ([]int, []int) {
	t, _, _ := strings.Cut(mediaType, "/")

	return n.exact[mediaType], n.ranges[t]
}

// decoder returns the first codec in mediaType's chain that can decode into target, or nil, and reports whether any
// codec claims mediaType.
func (n *Negotiator) decoder(mediaType string, target any) (Codec, bool) {
	exact, ranged := n.chains(mediaType)

	for i, j := 0, 0; i < len(exact) || j < len(ranged); {
		var next int

		if j == len(ranged) || i < len(exact) && exact[i] < ranged[j] {
			next = exact[i]
			i++
		} else {
			next = ranged[j]
			j++
		}

		if c := n.codecs[next]; c.CanDecode(target) {
			return c, true
		}
	}

	return nil, len(exact) > 0 || len(ranged) > 0
}

// supported returns the media types claimed by a codec that can decode into target, in chain order.
func (n *Negotiator) supported(target any) []string {
	types := []string{}

	for i, c := range n.codecs {
		if !c.CanDecode(target) {
			continue
		}

		for _, claim := range n.claims[i] {
			if !slices.Contains(types, claim) {
				types = append(types, claim)
			}
		}
	}

	return types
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
		if o.codec != last {
			last, able = o.codec, n.codecs[o.codec].CanEncode(v)
		}

		if able && !offered(available, o.mediaType) {
			available = append(available, o.mediaType)
			picked = append(picked, i)
		}
	}

	accepted, _, err := contenttype.GetAcceptableMediaType(r, available)
	if err != nil {
		return nil, n.notAcceptable(r, picked, err)
	}

	for i, mt := range available {
		if mt.Type == accepted.Type && mt.Subtype == accepted.Subtype {
			return n.codecs[n.offers[picked[i]].codec], nil
		}
	}

	return nil, n.notAcceptable(r, picked, nil)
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

// notAcceptable returns the failure of a request whose Accept header matched none of the picked offers, carrying
// contenttype's error when the header couldn't be parsed.
func (n *Negotiator) notAcceptable(r *http.Request, picked []int, err error) error {
	types := make([]string, 0, len(picked))

	for _, i := range picked {
		types = append(types, n.offers[i].name)
	}

	if errors.Is(err, contenttype.ErrNoAcceptableTypeFound) || errors.Is(err, contenttype.ErrNoAvailableTypeGiven) {
		err = nil
	}

	return &Error{Err: ErrNotAcceptable, MediaType: r.Header.Get("Accept"), Types: types, Cause: err}
}
