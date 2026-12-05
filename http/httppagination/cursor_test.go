package httppagination_test

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httppagination"
)

func TestCursorRoundTrip(t *testing.T) {
	s := newSigner(t, key("a"))

	for _, backward := range []bool{false, true} {
		want := httppagination.Cursor[orderKey]{Key: at(7), Backward: backward}

		text, err := httppagination.EncodeCursor(t.Context(), s, scope, want)
		require.NoError(t, err)

		assert.NotContains(t, text, "=")

		got, err := httppagination.DecodeCursor[orderKey](t.Context(), s, scope, text)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

func TestCursorTampered(t *testing.T) {
	s := newSigner(t, key("a"))
	text := encode(t, s, 7)

	// The last character may carry only padding bits, so it isn't tampered.
	for i := range len(text) - 1 {
		tampered := []byte(text)

		if tampered[i] == 'A' {
			tampered[i] = 'B'
		} else {
			tampered[i] = 'A'
		}

		_, err := httppagination.DecodeCursor[orderKey](t.Context(), s, scope, string(tampered))
		require.ErrorIs(t, err, httppagination.ErrInvalidCursor, "character %d", i)
	}
}

func TestCursorMalformed(t *testing.T) {
	s := newSigner(t, key("a"))

	for _, text := range []string{"", "not a cursor!", "AQ", encode(t, s, 7) + "=="} {
		_, err := httppagination.DecodeCursor[orderKey](t.Context(), s, scope, text)
		require.ErrorIs(t, err, httppagination.ErrInvalidCursor, "%q", text)
	}
}

func TestCursorUnknownVersion(t *testing.T) {
	s := newSigner(t, key("a"))

	raw, err := base64.RawURLEncoding.DecodeString(encode(t, s, 7))
	require.NoError(t, err)

	raw[0] = 2

	_, err = httppagination.DecodeCursor[orderKey](t.Context(), s, scope, base64.RawURLEncoding.EncodeToString(raw))
	require.ErrorIs(t, err, httppagination.ErrInvalidCursor)
}

func TestCursorAnotherScope(t *testing.T) {
	s := newSigner(t, key("a"))

	_, err := httppagination.DecodeCursor[orderKey](t.Context(), s, "/orders?status=closed", encode(t, s, 7))
	require.ErrorIs(t, err, httppagination.ErrInvalidCursor)
}

func TestCursorPayloadNotFittingTheKeyType(t *testing.T) {
	s := newSigner(t, key("a"))

	type stringID struct {
		ID string `json:"id"`
	}

	type other struct {
		Other int `json:"other"`
	}

	wrongType, err := httppagination.EncodeCursor(
		t.Context(),
		s,
		scope,
		httppagination.Cursor[stringID]{Key: stringID{"7"}},
	)
	require.NoError(t, err)

	unknownMember, err := httppagination.EncodeCursor(
		t.Context(),
		s,
		scope,
		httppagination.Cursor[other]{Key: other{7}},
	)
	require.NoError(t, err)

	for _, text := range []string{wrongType, unknownMember} {
		_, err = httppagination.DecodeCursor[orderKey](t.Context(), s, scope, text)
		require.ErrorIs(t, err, httppagination.ErrInvalidCursor)
	}
}

func TestCursorUnencodableKey(t *testing.T) {
	_, err := httppagination.EncodeCursor(t.Context(), newSigner(t, key("a")), scope,
		httppagination.Cursor[chan int]{Key: make(chan int)})

	require.Error(t, err)
}

func TestScope(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		same bool
	}{
		{
			name: "reordered parameters",
			a:    "/orders?status=open&sort=created",
			b:    "/orders?sort=created&status=open",
			same: true,
		},
		{
			name: "changed per_page",
			a:    "/orders?status=open&per_page=20",
			b:    "/orders?status=open&per_page=50",
			same: true,
		},
		{name: "cursor ignored", a: "/orders?status=open&cursor=abc", b: "/orders?status=open", same: true},
		{name: "changed filter", a: "/orders?status=open", b: "/orders?status=closed", same: false},
		{name: "empty filter", a: "/orders?status=", b: "/orders", same: false},
		{name: "changed path", a: "/orders?status=open", b: "/invoices?status=open", same: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b := httppagination.Scope(mustURL(t, tt.a)), httppagination.Scope(mustURL(t, tt.b))

			if tt.same {
				assert.Equal(t, a, b)
			} else {
				assert.NotEqual(t, a, b)
			}
		})
	}
}

func TestCursorAcrossReorderedRequests(t *testing.T) {
	s := newSigner(t, key("a"))

	issued := httppagination.Scope(mustURL(t, "/orders?status=open&sort=created&per_page=20"))
	sent := httppagination.Scope(mustURL(t, "/orders?sort=created&status=open&per_page=50"))

	text, err := httppagination.EncodeCursor(t.Context(), s, issued, httppagination.Cursor[orderKey]{Key: at(7)})
	require.NoError(t, err)

	got, err := httppagination.DecodeCursor[orderKey](t.Context(), s, sent, text)
	require.NoError(t, err)
	assert.Equal(t, at(7), got.Key)
}
