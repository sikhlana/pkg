package httprestclient

import (
	"io"
	"slices"
	"strconv"
	"strings"

	"resty.dev/v3"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
)

// jsonKey is resty's fallback key for every content type containing "json", where its own JSON coders live.
const jsonKey = "json"

// register registers with c, for each of contentTypes, one encoder and one decoder walking the chain of its media type,
// and the application/json chain under resty's json key when a codec claims application/json, so responses such as
// application/json; charset=utf-8 and application/problem+json reach it too. codecs are in chain order.
func register(c *resty.Client, codecs []httpnegotiation.Codec) {
	for _, ct := range contentTypes(codecs) {
		mt, _, _ := strings.Cut(ct, ";")
		chain := chainOf(codecs, strings.TrimSpace(mt))

		// A codec writes ct, but none claims it, so there's nothing to decode it with either.
		if len(chain) == 0 {
			continue
		}

		enc, dec := encoder(chain), decoder(chain)

		c.AddContentTypeEncoder(ct, enc).AddContentTypeDecoder(ct, dec)

		if ct == "application/json" {
			c.AddContentTypeEncoder(jsonKey, enc).AddContentTypeDecoder(jsonKey, dec)
		}
	}
}

// contentTypes returns the exact media types codecs claim and the Content-Types they write, lowercased, each once, in
// chain order. A written type may carry parameters, or be claimed only through a range, and resty looks a coder up by
// the whole of it.
func contentTypes(codecs []httpnegotiation.Codec) []string {
	var types []string

	for _, codec := range codecs {
		for _, ct := range slices.Concat(codec.MediaTypes(), []string{codec.ContentType()}) {
			ct = strings.ToLower(ct)

			if ct != "" && !strings.HasSuffix(ct, "/*") && !slices.Contains(types, ct) {
				types = append(types, ct)
			}
		}
	}

	return types
}

// chainOf returns the codecs claiming mt, exactly or through its type's range, in chain order.
func chainOf(codecs []httpnegotiation.Codec, mt string) []httpnegotiation.Codec {
	t, _, _ := strings.Cut(mt, "/")

	var chain []httpnegotiation.Codec

	for _, codec := range codecs {
		for _, claim := range codec.MediaTypes() {
			claim = strings.ToLower(claim)

			if claim == mt || claim == t+"/*" {
				chain = append(chain, codec)

				break
			}
		}
	}

	return chain
}

// encoder returns a resty encoder using the first codec in chain that can encode the body. When none can, the first
// codec encodes it and reports why it can't.
func encoder(chain []httpnegotiation.Codec) resty.ContentTypeEncoder {
	return func(w io.Writer, v any) error {
		for _, codec := range chain {
			if codec.CanEncode(v) {
				return codec.Encode(w, v)
			}
		}

		return chain[0].Encode(w, v)
	}
}

// decoder returns a resty decoder using the first codec in chain that can decode into the target. When none can, the
// first codec decodes and reports why it can't.
func decoder(chain []httpnegotiation.Codec) resty.ContentTypeDecoder {
	return func(r io.Reader, target any) error {
		for _, codec := range chain {
			if codec.CanDecode(target) {
				return codec.Decode(r, target)
			}
		}

		return chain[0].Decode(r, target)
	}
}

// negotiate returns a request middleware setting a request's Accept and Content-Type from codecs, in chain order, as
// NewProvider describes. It runs before resty merges the client's headers into the request's, so it checks both.
func negotiate(codecs []httpnegotiation.Codec) resty.RequestMiddleware {
	return func(c *resty.Client, r *resty.Request) error {
		if a, ok := accept(codecs, r.Result); ok && !headerSet(c, r, "Accept") {
			r.Header.Set("Accept", a)
		}

		if contentType, ok := bodyType(codecs, r.Body); ok && !headerSet(c, r, "Content-Type") {
			r.Header.Set("Content-Type", contentType)
		}

		return nil
	}
}

// headerSet reports whether r or c sets the header key.
func headerSet(c *resty.Client, r *resty.Request, key string) bool {
	return r.Header.Get(key) != "" || c.Header().Get(key) != ""
}

// accept returns the Accept header for a request with result: the first claimed media type of each codec that writes
// and can decode result, in chain order, each once, with q falling by 0.1 after the first. It reports false when no
// codec can: resty sends no Accept by default, and a request no codec changes is sent as it would be without them.
func accept(codecs []httpnegotiation.Codec, result any) (string, bool) {
	if result == nil {
		return "", false
	}

	var types []string

	for _, codec := range codecs {
		if codec.ContentType() == "" || !codec.CanDecode(result) {
			continue
		}

		if mt := codec.MediaTypes()[0]; !slices.Contains(types, mt) {
			types = append(types, mt)
		}
	}

	if len(types) == 0 {
		return "", false
	}

	var b strings.Builder

	for i, mt := range types {
		if i > 0 {
			b.WriteString(", ")
		}

		b.WriteString(mt)

		if i > 0 {
			b.WriteString(";q=0.")
			b.WriteString(strconv.Itoa(max(10-i, 1)))
		}
	}

	return b.String(), true
}

// bodyType returns the Content-Type for body: the written media type of the first codec that can encode it. It
// reports false for a string, []byte or io.Reader body, which resty writes as it is and labels itself, and for a body
// no codec can encode.
func bodyType(codecs []httpnegotiation.Codec, body any) (string, bool) {
	switch body.(type) {
	case nil, string, []byte, io.Reader:
		return "", false
	}

	for _, codec := range codecs {
		if codec.ContentType() != "" && codec.CanEncode(body) {
			return codec.ContentType(), true
		}
	}

	return "", false
}
