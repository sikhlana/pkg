package httpauth_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"hash/crc32"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpauth"
)

// base62Alphabet is the alphabet keys are written in, used to render checksums independently of httpauth.
const base62Alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

// base62 renders n in base62, zero-padded to width characters.
func base62(n uint64, width int) string {
	b := make([]byte, width)

	for i := width - 1; i >= 0; i-- {
		b[i] = base62Alphabet[n%62]
		n /= 62
	}

	return string(b)
}

// keyFormat returns the format of keys under prefix, requiring it.
func keyFormat(t *testing.T, prefix string) httpauth.KeyFormat {
	t.Helper()

	f, err := httpauth.NewKeyFormat(prefix)
	require.NoError(t, err)

	return f
}

// table is a keys table a lookup reads by hash, counting the lookups.
type table struct {
	mu      sync.Mutex
	rows    map[httpauth.KeyHash]principal
	lookups atomic.Int32
}

// newTable returns an empty table.
func newTable() *table {
	return &table{rows: map[httpauth.KeyHash]principal{}}
}

// store keeps p under h, as the app stores a generated key's hash.
func (tb *table) store(h httpauth.KeyHash, p principal) {
	tb.mu.Lock()
	defer tb.mu.Unlock()

	tb.rows[h] = p
}

// byKeyHash is the table's lookup, refusing an unknown hash as an sqlc query wrapping sql.ErrNoRows does.
func (tb *table) byKeyHash(_ context.Context, h httpauth.KeyHash) (principal, error) {
	tb.lookups.Add(1)

	tb.mu.Lock()
	defer tb.mu.Unlock()

	p, ok := tb.rows[h]

	if !ok {
		return principal{}, fmt.Errorf("%w: %w", httpauth.ErrInvalidToken, sql.ErrNoRows)
	}

	return p, nil
}

func TestGeneratedKeyShape(t *testing.T) {
	t.Parallel()

	key := keyFormat(t, "acme_pat").Generate()

	body, ok := strings.CutPrefix(key.Token, "acme_pat_")
	require.True(t, ok, "%s starts with its prefix", key.Token)
	require.Len(t, body, 36)

	for _, c := range body {
		assert.Contains(t, base62Alphabet, string(c), "%s holds only base62 characters", key.Token)
	}

	head, sum := key.Token[:len(key.Token)-6], key.Token[len(key.Token)-6:]
	assert.Equal(t, base62(uint64(crc32.ChecksumIEEE([]byte(head))), 6), sum, "the last 6 are the checksum")

	assert.Equal(t, "acme_pat_..."+key.Token[len(key.Token)-4:], key.Hint)
	assert.Equal(t, httpauth.KeyHash(sha256.Sum256([]byte(key.Token))), key.Hash)
}

func TestGeneratedKeysDiffer(t *testing.T) {
	t.Parallel()

	f := keyFormat(t, "acme_pat")
	a, b := f.Generate(), f.Generate()

	assert.NotEqual(t, a.Token, b.Token)
	assert.NotEqual(t, a.Hash, b.Hash)
}

func TestKeyPrefixIsValidated(t *testing.T) {
	t.Parallel()

	for _, prefix := range []string{
		"acme_",
		"Acme",
		"acme__pat",
		"1acme",
		"acme-pat",
		"",
		strings.Repeat("a", 33),
	} {
		_, err := httpauth.NewKeyFormat(prefix)

		require.ErrorIs(t, err, httpauth.ErrInvalidPrefix, "prefix %q", prefix)
		require.ErrorContains(t, err, fmt.Sprintf("%q", prefix))
	}

	for _, prefix := range []string{"a", "acme", "acme_pat", "ghp2", strings.Repeat("a", 32)} {
		_, err := httpauth.NewKeyFormat(prefix)

		require.NoError(t, err, "prefix %q", prefix)
	}
}

func TestKeyWithABadChecksumIsRefusedWithoutALookup(t *testing.T) {
	t.Parallel()

	f := keyFormat(t, "acme_pat")
	key := f.Generate()
	tb := newTable()
	tb.store(key.Hash, principal{UserID: 42})

	s := newServer(httpauth.Required(httpauth.Keys(f, tb.byKeyHash)).Middleware())

	// One character of the random part changed to another base62 character.
	i := len("acme_pat_") + 3
	changed := []byte(key.Token)
	changed[i] = base62Alphabet[(strings.IndexByte(base62Alphabet, changed[i])+1)%62]

	rec := s.get(t, "Bearer "+string(changed))

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, []string{`Bearer error="invalid_token"`}, rec.Header().Values("WWW-Authenticate"))
	assert.Zero(t, tb.lookups.Load(), "the lookup isn't called")
	assert.Zero(t, s.handled.Load())
}

func TestMalformedAndUnknownKeysLookAlike(t *testing.T) {
	t.Parallel()

	f := keyFormat(t, "acme_pat")
	known, unknown := f.Generate(), f.Generate()
	tb := newTable()
	tb.store(known.Hash, principal{UserID: 42})

	s := newServer(httpauth.Required(httpauth.Keys(f, tb.byKeyHash)).Middleware())

	malformed := known.Token[:len(known.Token)-1] + "?"
	badChecksum := unknown.Token[:len(unknown.Token)-6] + "000000"

	if badChecksum == unknown.Token {
		badChecksum = unknown.Token[:len(unknown.Token)-6] + "000001"
	}

	first := s.get(t, "Bearer "+unknown.Token)

	require.Equal(t, http.StatusUnauthorized, first.Code)

	for _, token := range []string{badChecksum, malformed} {
		rec := s.get(t, "Bearer "+token)

		assert.Equal(t, first.Code, rec.Code, token)
		assert.Equal(t, first.Header(), rec.Header(), token)
		assert.Equal(t, first.Body.String(), rec.Body.String(), token)
	}

	assert.Equal(t, int32(1), tb.lookups.Load(), "only the well-formed key is looked up")
}

func TestKeysAreLookedUpByTheirHash(t *testing.T) {
	t.Parallel()

	f := keyFormat(t, "acme_pat")
	key := f.Generate()

	var received atomic.Pointer[httpauth.KeyHash]

	tb := newTable()
	tb.store(key.Hash, principal{UserID: 42})

	lookup := func(ctx context.Context, h httpauth.KeyHash) (principal, error) {
		received.Store(&h)

		return tb.byKeyHash(ctx, h)
	}

	s := newServer(httpauth.Required(httpauth.Keys(f, lookup)).Middleware())

	require.Equal(t, http.StatusNoContent, s.get(t, "Bearer "+key.Token).Code)

	require.NotNil(t, received.Load())
	assert.Equal(t, key.Hash, *received.Load(), "the lookup receives the stored hash")

	got, ok := s.principal()
	assert.True(t, ok)
	assert.Equal(t, principal{UserID: 42}, got, "the handler runs with the row's principal")
}

func TestKeyLookupFailureIsNotARefusal(t *testing.T) {
	t.Parallel()

	f := keyFormat(t, "acme_pat")
	errDown := errors.New("dial tcp 127.0.0.1:5432: connection refused")

	s := newServer(httpauth.Required(httpauth.Keys(f, func(context.Context, httpauth.KeyHash) (principal, error) {
		return principal{}, errDown
	})).Middleware())

	rec := s.get(t, "Bearer "+f.Generate().Token)

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Empty(t, rec.Header().Values("WWW-Authenticate"))
	assert.Zero(t, s.handled.Load())
}

func TestOverlappingPrefixes(t *testing.T) {
	t.Parallel()

	acme, pat := keyFormat(t, "acme"), keyFormat(t, "acme_pat")
	acmeKeys, patKeys := newTable(), newTable()
	key := pat.Generate()
	patKeys.store(key.Hash, principal{UserID: 42})

	s := newServer(httpauth.Required(
		httpauth.Keys(acme, acmeKeys.byKeyHash),
		httpauth.Keys(pat, patKeys.byKeyHash),
	).Middleware())

	require.Equal(t, http.StatusNoContent, s.get(t, "Bearer "+key.Token).Code)

	got, _ := s.principal()
	assert.Equal(t, principal{UserID: 42}, got)
	assert.Zero(t, acmeKeys.lookups.Load(), "the acme authenticator doesn't match an acme_pat key")
	assert.Equal(t, int32(1), patKeys.lookups.Load())
}

func TestKeyAuthenticatorRefusesATokenItDoesNotMatch(t *testing.T) {
	t.Parallel()

	tb := newTable()
	auth := httpauth.Keys(keyFormat(t, "acme_pat"), tb.byKeyHash)

	assert.False(t, auth.Matches("acme_pat_short"))

	_, err := auth.Authenticate(t.Context(), "acme_pat_short")

	require.ErrorIs(t, err, httpauth.ErrInvalidToken)
	assert.Zero(t, tb.lookups.Load())
}

func TestKeyAuthenticatorSaysAChecksumIsWrong(t *testing.T) {
	t.Parallel()

	tb := newTable()
	auth := httpauth.Keys(keyFormat(t, "acme_pat"), tb.byKeyHash)
	mistyped := "acme_pat_" + strings.Repeat("0", 36)

	_, err := auth.Authenticate(t.Context(), mistyped)

	require.ErrorIs(t, err, httpauth.ErrInvalidToken)
	require.EqualError(t, err, "invalid bearer token: checksum mismatch")
	assert.Zero(t, tb.lookups.Load())
}

func TestKeyGuardDescribesItsSecurityScheme(t *testing.T) {
	t.Parallel()

	g := httpauth.Required(httpauth.Keys(keyFormat(t, "acme_pat"), newTable().byKeyHash))

	schemes := g.SecuritySchemes()

	require.Contains(t, schemes, "key.acme_pat")
	assert.JSONEq(t, `{"type":"http","scheme":"bearer","bearerFormat":"acme_pat"}`, string(schemes["key.acme_pat"]))
	assert.Len(t, schemes, 1)
	assert.False(t, g.Optional())
}
