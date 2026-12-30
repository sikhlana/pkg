package httppagination

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"net/url"

	"go.saifmahmud.name/pkg/crypt"
)

// cursorPurpose is the crypt purpose every cursor is signed for. It's a wire constant: changing it fails every cursor
// issued under the old value.
const cursorPurpose = "httppagination"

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
	Scope     []byte `json:"s"`
}

// EncodeCursor returns c as an opaque cursor for the listing scope names, as Scope builds it: a token k signs for the
// purpose httppagination, never expiring, whose payload holds the key, the direction and the scope's SHA-256 as JSON.
// The scope is bound but not sent. It fails for a key JSON can't encode, or when k fails to sign.
func EncodeCursor[K any](ctx context.Context, k *crypt.Keyring, scope string, c Cursor[K]) (string, error) {
	direction := directionNext

	if c.Backward {
		direction = directionPrev
	}

	payload, err := encodePayload(cursorPayload[K]{Key: c.Key, Direction: direction, Scope: scopeSum(scope)})
	if err != nil {
		return "", fmt.Errorf("encoding cursor key: %w", err)
	}

	text, err := k.Sign(ctx, cursorPurpose, payload, 0)
	if err != nil {
		return "", fmt.Errorf("signing cursor: %w", err)
	}

	return text, nil
}

// DecodeCursor returns the cursor text holds, checked against scope. Every failure matches ErrInvalidCursor: text k
// doesn't verify for the purpose httppagination under any of its keys, a payload that doesn't decode into K exactly,
// or a cursor issued for another scope.
func DecodeCursor[K any](ctx context.Context, k *crypt.Keyring, scope, text string) (Cursor[K], error) {
	opened, err := k.Verify(ctx, cursorPurpose, text)
	if err != nil {
		return Cursor[K]{}, fmt.Errorf("%w: bad signature", ErrInvalidCursor)
	}

	var p cursorPayload[K]

	if err = json.Unmarshal(opened.Value, &p, json.RejectUnknownMembers(true)); err != nil {
		return Cursor[K]{}, fmt.Errorf("%w: decoding key: %w", ErrInvalidCursor, err)
	}

	// A column the payload lacks, as after a deploy adds one to K, decodes as zero, which could restart the scroll. The
	// key it decoded into then encodes to something else.
	if payload, encodeErr := encodePayload(p); encodeErr != nil || !bytes.Equal(payload, opened.Value) {
		return Cursor[K]{}, fmt.Errorf("%w: another key type", ErrInvalidCursor)
	}

	// The sum is inside the signed payload, so only the server can have made it, and nothing secret is compared.
	if !bytes.Equal(p.Scope, scopeSum(scope)) {
		return Cursor[K]{}, fmt.Errorf("%w: another scope", ErrInvalidCursor)
	}

	return Cursor[K]{Key: p.Key, Backward: p.Direction == directionPrev}, nil
}

// encodePayload returns p as JSON, the same bytes each time.
func encodePayload[K any](p cursorPayload[K]) ([]byte, error) {
	return json.Marshal(p, json.Deterministic(true))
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

// scopeSum returns the SHA-256 of scope, which a cursor's payload carries in place of the scope itself.
func scopeSum(scope string) []byte {
	sum := sha256.Sum256([]byte(scope))

	return sum[:]
}
