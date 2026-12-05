package httppagination

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/v2"
	"fmt"
	"net/url"
	"slices"
)

// cursorVersion is the cursor format's version, its first byte.
const cursorVersion byte = 1

// tagSize is the length of a cursor's HMAC-SHA256 tag, its last bytes.
const tagSize = sha256.Size

// The directions a cursor's payload holds.
const (
	directionNext = "next"
	directionPrev = "prev"
)

// Cursor is a decoded cursor: the sort-key values of the row a page starts after, and whether the page reads
// backwards, before that row. K is the endpoint's key type, a struct of its sort columns ending in a unique one, such
// as (created_at, id); without a total order, keyset pages skip or repeat rows.
type Cursor[K any] struct {
	// Key holds the boundary row's sort-key values.
	Key K

	// Backward reports whether the page holds the rows before Key, in reverse sort order, rather than those after it.
	Backward bool
}

// cursorPayload is a cursor's signed JSON payload.
type cursorPayload[K any] struct {
	Key       K      `json:"k"`
	Direction string `json:"d"`
}

// EncodeCursor returns c as an opaque cursor for the listing scope names, as Scope builds it: a version byte, the key
// and direction as JSON, and an HMAC-SHA256 tag over the version, the scope and the payload, signed with s's first
// key, in unpadded URL-safe base64. The scope is signed but not sent. It fails only for a key JSON can't encode.
func EncodeCursor[K any](ctx context.Context, s *Signer, scope string, c Cursor[K]) (string, error) {
	direction := directionNext

	if c.Backward {
		direction = directionPrev
	}

	payload, err := json.Marshal(cursorPayload[K]{Key: c.Key, Direction: direction})
	if err != nil {
		return "", fmt.Errorf("encoding cursor key: %w", err)
	}

	msg := slices.Concat([]byte{cursorVersion}, payload)

	return base64.RawURLEncoding.EncodeToString(slices.Concat(msg, s.sign(ctx, signed(scope, payload)))), nil
}

// DecodeCursor returns the cursor text holds, checked against scope. Every failure matches ErrInvalidCursor: text
// that isn't unpadded URL-safe base64 or is too short, an unknown version, a tag no key of s's gives, a cursor issued
// for another scope, or a payload that doesn't decode into K exactly.
func DecodeCursor[K any](ctx context.Context, s *Signer, scope, text string) (Cursor[K], error) {
	raw, err := base64.RawURLEncoding.DecodeString(text)

	if err != nil || len(raw) < 1+tagSize {
		return Cursor[K]{}, fmt.Errorf("%w: malformed", ErrInvalidCursor)
	}

	if raw[0] != cursorVersion {
		return Cursor[K]{}, fmt.Errorf("%w: unknown version %d", ErrInvalidCursor, raw[0])
	}

	payload, sum := raw[1:len(raw)-tagSize], raw[len(raw)-tagSize:]

	if !s.verify(ctx, signed(scope, payload), sum) {
		return Cursor[K]{}, fmt.Errorf("%w: bad signature", ErrInvalidCursor)
	}

	var p cursorPayload[K]

	if err = json.Unmarshal(payload, &p, json.RejectUnknownMembers(true)); err != nil {
		return Cursor[K]{}, fmt.Errorf("%w: decoding key: %w", ErrInvalidCursor, err)
	}

	return Cursor[K]{Key: p.Key, Backward: p.Direction == directionPrev}, nil
}

// Scope returns the listing a cursor for the request URL u is bound to: its escaped path and its query parameters
// other than cursor and per_page, encoded in key order. Reordering parameters or changing the page size keeps the
// scope; changing a filter or the path doesn't.
func Scope(u *url.URL) string {
	values := u.Query()

	values.Del(paramCursor)
	values.Del(paramPerPage)

	return u.EscapedPath() + "?" + values.Encode()
}

// signed returns what a cursor's tag covers: the version, the scope's length as 4 bytes big-endian, the scope and the
// payload.
func signed(scope string, payload []byte) []byte {
	msg := make([]byte, 0, 1+4+len(scope)+len(payload))
	msg = append(msg, cursorVersion)
	msg = binary.BigEndian.AppendUint32(msg, uint32(len(scope))) //nolint:gosec // A URL is far shorter than 4 GiB.
	msg = append(msg, scope...)

	return append(msg, payload...)
}
