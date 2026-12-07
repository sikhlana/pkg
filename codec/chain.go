package codec

import (
	"cmp"
	"fmt"
	"iter"
	"mime"
	"slices"
	"strings"
)

// Chain is a set of codecs in the order they're asked: lowest order first, then by the media type each writes, or the
// first it claims when it writes none, then by the first it claims. It never changes once built, so it's safe for
// concurrent use and to copy. The zero Chain has no codecs: it claims nothing, decodes nothing and encodes nothing.
type Chain struct {
	codecs []Codec
	claims [][]string
	exact  map[string][]int
	ranges map[string][]int
}

// entry is a codec being placed in the chain order.
type entry struct {
	codec  Codec
	claims []string
	order  int
	key    string
}

// NewChain returns a Chain of the given codecs, leaving out a nil codec, a nil pointer, func, map, slice or channel
// behind one, either wrapped by Ordered, and one claiming no media type. Claims are lowercased and kept once per codec.
// Codecs are placed by their order, lowest first, then by the media type each writes, or the first it claims when it
// writes none, then by the first it claims. It fails with ErrDuplicateMediaType, naming the media type and both codecs,
// when two codecs of equal order claim overlapping media types: the same one, or a type range and a type within it; and
// with ErrInvalidMediaType, naming the claim and the codec, when a codec claims a media type that doesn't parse as
// type/subtype, carries parameters, or has * as its type. The order the codecs are given in never changes the chain.
func NewChain(codecs ...Codec) (Chain, error) {
	entries := make([]entry, 0, len(codecs))

	for _, c := range codecs {
		if absent(c) {
			continue
		}

		claims, err := claimsOf(c)
		if err != nil {
			return Chain{}, err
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
		return cmp.Or(
			cmp.Compare(a.order, b.order),
			strings.Compare(a.key, b.key),
			strings.Compare(a.claims[0], b.claims[0]),
		)
	})

	if err := checkOverlaps(entries); err != nil {
		return Chain{}, err
	}

	ch := Chain{exact: map[string][]int{}, ranges: map[string][]int{}}

	for i, e := range entries {
		ch.codecs = append(ch.codecs, e.codec)
		ch.claims = append(ch.claims, e.claims)

		for _, claim := range e.claims {
			if t, ok := rangeType(claim); ok {
				ch.ranges[t] = append(ch.ranges[t], i)
			} else {
				ch.exact[claim] = append(ch.exact[claim], i)
			}
		}
	}

	return ch, nil
}

// claimsOf returns the media types c claims, lowercased, each once. It fails with ErrInvalidMediaType for a claim a
// content type could never match: one that doesn't parse as type/subtype, carries parameters, or has * as its type.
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

// Codecs returns the chain's codecs in chain order, as they were given, Ordered wrappers included.
func (ch Chain) Codecs() []Codec {
	return slices.Clone(ch.codecs)
}

// All yields each codec in chain order with the claims the chain stored for it, lowercased and each once. The yielded
// slices are the chain's own and must not be modified.
func (ch Chain) All() iter.Seq2[Codec, []string] {
	return func(yield func(Codec, []string) bool) {
		for i, c := range ch.codecs {
			if !yield(c, ch.claims[i]) {
				return
			}
		}
	}
}

// Claimed reports whether any codec claims the bare media type mediaType, such as application/json, exactly or
// through its type's range, matched without case. It asks no codec whether it can decode anything.
func (ch Chain) Claimed(mediaType string) bool {
	exact, ranged := ch.lookup(mediaType)

	return len(exact) > 0 || len(ranged) > 0
}

// Decoder returns the first codec in chain order that claims the bare media type mediaType, exactly or through its
// type's range, and can decode into target, and reports whether any codec claims mediaType at all. mediaType is
// matched without case; a caller holding a full content type parses it with mime.ParseMediaType first.
func (ch Chain) Decoder(mediaType string, target any) (Codec, bool) {
	exact, ranged := ch.lookup(mediaType)

	for i, j := 0, 0; i < len(exact) || j < len(ranged); {
		var next int

		if j == len(ranged) || i < len(exact) && exact[i] < ranged[j] {
			next = exact[i]
			i++
		} else {
			next = ranged[j]
			j++
		}

		if c := ch.codecs[next]; c.CanDecode(target) {
			return c, true
		}
	}

	return nil, len(exact) > 0 || len(ranged) > 0
}

// Encoder returns the first codec in chain order that writes a media type and can encode v, reporting false when
// none can. A codec whose ContentType is empty only decodes, and is never returned.
func (ch Chain) Encoder(v any) (Codec, bool) {
	for _, c := range ch.codecs {
		if c.ContentType() != "" && c.CanEncode(v) {
			return c, true
		}
	}

	return nil, false
}

// Supported returns the media types claimed by the codecs that can decode into target, in chain order, each once. It
// returns an empty, non-nil slice when none can.
func (ch Chain) Supported(target any) []string {
	types := []string{}

	for i, c := range ch.codecs {
		if !c.CanDecode(target) {
			continue
		}

		for _, claim := range ch.claims[i] {
			if !slices.Contains(types, claim) {
				types = append(types, claim)
			}
		}
	}

	return types
}

// lookup returns the indexes of the codecs claiming mediaType exactly and through its type's range, each in chain
// order.
func (ch Chain) lookup(mediaType string) ([]int, []int) {
	mediaType = strings.ToLower(mediaType)
	t, _, _ := strings.Cut(mediaType, "/")

	return ch.exact[mediaType], ch.ranges[t]
}
