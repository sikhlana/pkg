package httppagination_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/crypt"
	"go.saifmahmud.name/pkg/http/httppagination"
)

func TestCursorRoundTrip(t *testing.T) {
	k := newKeyring(t, key("a"))

	for _, backward := range []bool{false, true} {
		want := httppagination.Cursor[orderKey]{Key: at(7), Backward: backward}

		text, err := httppagination.EncodeCursor(t.Context(), k, scope, want)
		require.NoError(t, err)

		assert.NotContains(t, text, "=")

		got, err := httppagination.DecodeCursor[orderKey](t.Context(), k, scope, text)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

func TestCursorTampered(t *testing.T) {
	k := newKeyring(t, key("a"))
	text := encode(t, k, 7)

	// The last character may carry only padding bits, so it isn't tampered.
	for i := range len(text) - 1 {
		tampered := []byte(text)

		if tampered[i] == 'A' {
			tampered[i] = 'B'
		} else {
			tampered[i] = 'A'
		}

		_, err := httppagination.DecodeCursor[orderKey](t.Context(), k, scope, string(tampered))
		require.ErrorIs(t, err, httppagination.ErrInvalidCursor, "character %d", i)
	}
}

func TestCursorMalformed(t *testing.T) {
	k := newKeyring(t, key("a"))

	for _, text := range []string{"", "not a cursor!", "AQ", encode(t, k, 7) + "=="} {
		_, err := httppagination.DecodeCursor[orderKey](t.Context(), k, scope, text)
		require.ErrorIs(t, err, httppagination.ErrInvalidCursor, "%q", text)
	}
}

func TestCursorAnotherScope(t *testing.T) {
	k := newKeyring(t, key("a"))

	_, err := httppagination.DecodeCursor[orderKey](t.Context(), k, "/orders?status=closed", encode(t, k, 7))
	require.ErrorIs(t, err, httppagination.ErrInvalidCursor)
}

func TestCursorPayloadNotFittingTheKeyType(t *testing.T) {
	k := newKeyring(t, key("a"))

	type stringID struct {
		ID string `json:"id"`
	}

	type other struct {
		Other int `json:"other"`
	}

	wrongType, err := httppagination.EncodeCursor(
		t.Context(),
		k,
		scope,
		httppagination.Cursor[stringID]{Key: stringID{"7"}},
	)
	require.NoError(t, err)

	unknownMember, err := httppagination.EncodeCursor(
		t.Context(),
		k,
		scope,
		httppagination.Cursor[other]{Key: other{7}},
	)
	require.NoError(t, err)

	for _, text := range []string{wrongType, unknownMember} {
		_, err = httppagination.DecodeCursor[orderKey](t.Context(), k, scope, text)
		require.ErrorIs(t, err, httppagination.ErrInvalidCursor)
	}
}

func TestCursorUnencodableKey(t *testing.T) {
	_, err := httppagination.EncodeCursor(t.Context(), newKeyring(t, key("a")), scope,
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
	k := newKeyring(t, key("a"))

	issued := httppagination.Scope(mustURL(t, "/orders?status=open&sort=created&per_page=20"))
	sent := httppagination.Scope(mustURL(t, "/orders?sort=created&status=open&per_page=50"))

	text, err := httppagination.EncodeCursor(t.Context(), k, issued, httppagination.Cursor[orderKey]{Key: at(7)})
	require.NoError(t, err)

	got, err := httppagination.DecodeCursor[orderKey](t.Context(), k, sent, text)
	require.NoError(t, err)
	assert.Equal(t, at(7), got.Key)
}

// claims returns the claims of the crypt token text as JSON members, and the payload base64-decoded from its dat
// claim.
func claims(t *testing.T, text string) (map[string]json.RawMessage, []byte) {
	t.Helper()

	parts := strings.Split(text, ".")
	require.Len(t, parts, 3)

	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)

	var members map[string]json.RawMessage

	require.NoError(t, json.Unmarshal(raw, &members))

	var dat string

	require.NoError(t, json.Unmarshal(members["dat"], &dat))

	payload, err := base64.StdEncoding.DecodeString(dat)
	require.NoError(t, err)

	return members, payload
}

func TestCursorScopeStaysOffTheWire(t *testing.T) {
	text := encode(t, newKeyring(t, key("a")), 7)
	_, payload := claims(t, text)

	parts := strings.Split(text, ".")
	decoded := [][]byte{payload}

	for _, part := range parts {
		raw, err := base64.RawURLEncoding.DecodeString(part)
		require.NoError(t, err)

		decoded = append(decoded, raw)
	}

	for _, raw := range decoded {
		for _, leak := range []string{"/orders", "status", "open"} {
			assert.NotContains(t, string(raw), leak)
		}
	}
}

func TestCursorNeverExpires(t *testing.T) {
	members, _ := claims(t, encode(t, newKeyring(t, key("a")), 7))

	assert.NotContains(t, members, "exp")
}

func TestCursorPreviousKeyStillListed(t *testing.T) {
	old := encode(t, newKeyring(t, key("a")), 1)

	// The new key moves first; the old key stays listed.
	rotated := newKeyring(t, key("b"), key("a"))

	assert.True(t, accepts(t, rotated, old))

	fresh := encode(t, rotated, 2)

	assert.True(t, accepts(t, newKeyring(t, key("b")), fresh))
	assert.False(t, accepts(t, newKeyring(t, key("a")), fresh))
}

func TestCursorKeyRemoved(t *testing.T) {
	old := encode(t, newKeyring(t, key("a")), 1)

	_, err := httppagination.DecodeCursor[orderKey](t.Context(), newKeyring(t, key("b"), key("c")), scope, old)
	require.ErrorIs(t, err, httppagination.ErrInvalidCursor)
}

func TestCursorSignedForAnotherPurpose(t *testing.T) {
	k := newKeyring(t, key("a"))

	// The other token carries a genuine cursor's payload, so only the purpose tells them apart.
	_, payload := claims(t, encode(t, k, 7))

	other, err := k.Sign(t.Context(), "other", payload, 0)
	require.NoError(t, err)

	_, err = httppagination.DecodeCursor[orderKey](t.Context(), k, scope, other)
	require.ErrorIs(t, err, httppagination.ErrInvalidCursor)

	// And a cursor doesn't verify for another use.
	_, err = k.Verify(t.Context(), "other", encode(t, k, 7))
	require.ErrorIs(t, err, crypt.ErrInvalid)
}
