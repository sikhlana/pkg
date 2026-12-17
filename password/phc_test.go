package password_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/password"
)

// referenceHash is phc-winner-argon2's argon2id test vector: "password" under salt "somesalt", 64 MiB, 2 iterations,
// 1 lane.
const referenceHash = "$argon2id$v=19$m=65536,t=2,p=1$c29tZXNhbHQ$CTFhFdXPJO1aFaMaO6Mm5c8y7cJHAph8ArZWb2GRPPc"

func TestPHCRoundTripsTheReferenceHash(t *testing.T) {
	t.Parallel()

	got, err := password.RoundTrip(referenceHash)
	require.NoError(t, err)
	assert.Equal(t, referenceHash, got)

	res, err := newHasher(t, small, fast).Verify(t.Context(), "password", referenceHash)
	require.NoError(t, err)
	assert.True(t, res.Match, "x/crypto derives the reference implementation's key")
}

func TestPHCRoundTripsAHash(t *testing.T) {
	t.Parallel()

	s := hash(t, newHasher(t, small, fast), "correct horse")

	got, err := password.RoundTrip(s)
	require.NoError(t, err)
	assert.Equal(t, s, got)
}

func TestPHCRefusesMalformedHashes(t *testing.T) {
	t.Parallel()

	salt8 := []byte("somesalt")
	salt16 := bytes.Repeat([]byte("s"), 16)
	key := "CTFhFdXPJO1aFaMaO6Mm5c8y7cJHAph8ArZWb2GRPPc"

	for name, s := range map[string]string{
		"empty":                "",
		"bcrypt":               "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy",
		"argon2i":              "$argon2i$v=19$m=65536,t=2,p=1$c29tZXNhbHQ$" + key,
		"another version":      "$argon2id$v=16$m=65536,t=2,p=1$c29tZXNhbHQ$" + key,
		"no version":           "$argon2id$m=65536,t=2,p=1$c29tZXNhbHQ$" + key,
		"no key":               "$argon2id$v=19$m=65536,t=2,p=1$c29tZXNhbHQ",
		"no parameters":        "$argon2id$v=19$c29tZXNhbHQ$" + key,
		"missing parallelism":  "$argon2id$v=19$m=65536,t=2$c29tZXNhbHQ$" + key,
		"extra parameter":      "$argon2id$v=19$m=65536,t=2,p=1,x=1$c29tZXNhbHQ$" + key,
		"parameters reordered": "$argon2id$v=19$t=2,m=65536,p=1$c29tZXNhbHQ$" + key,
		"extra field":          referenceHash + "$c29tZXNhbHQ",
		"padded salt":          "$argon2id$v=19$m=65536,t=2,p=1$c29tZXNhbHQ=$" + key,
		"padded key":           referenceHash + "=",
		"CR":                   referenceHash[:40] + "\r" + referenceHash[40:],
		"LF":                   referenceHash + "\n",
		"non-numeric memory":   "$argon2id$v=19$m=lots,t=2,p=1$c29tZXNhbHQ$" + key,
		"zero iterations":      "$argon2id$v=19$m=64,t=0,p=1$c29tZXNhbHQ$" + key,
		"zero lanes":           "$argon2id$v=19$m=64,t=1,p=0$c29tZXNhbHQ$" + key,
		"17 iterations":        "$argon2id$v=19$m=64,t=17,p=1$c29tZXNhbHQ$" + key,
		"256 lanes":            "$argon2id$v=19$m=4096,t=1,p=256$c29tZXNhbHQ$" + key,
		"memory over 1 GiB":    "$argon2id$v=19$m=1048577,t=1,p=1$c29tZXNhbHQ$" + key,
		"memory of 4 GiB":      "$argon2id$v=19$m=4194304,t=1,p=1$c29tZXNhbHQ$" + key,
		"under 8 KiB per lane": "$argon2id$v=19$m=31,t=1,p=4$c29tZXNhbHQ$" + key,
		"7-byte salt":          phcString("pw", 64, 1, 1, salt8[:7], 32),
		"4-byte key":           phcString("pw", 64, 1, 1, salt16, 4),
		"empty key":            "$argon2id$v=19$m=64,t=1,p=1$c29tZXNhbHQ$",
		"65-byte key":          phcString("pw", 64, 1, 1, salt16, 65),
		"invalid base64 salt":  "$argon2id$v=19$m=64,t=1,p=1$c29t*XNhbHQ$" + key,
		"leading zero memory":  "$argon2id$v=19$m=065536,t=2,p=1$c29tZXNhbHQ$" + key,
		"leading zero t":       "$argon2id$v=19$m=65536,t=02,p=1$c29tZXNhbHQ$" + key,
		"leading zero p":       "$argon2id$v=19$m=65536,t=2,p=01$c29tZXNhbHQ$" + key,
		"65-byte salt":         phcString("pw", 64, 1, 1, bytes.Repeat([]byte("s"), 65), 32),
		"over 512 bytes":       "$argon2id$v=19$m=64,t=1,p=1$" + strings.Repeat("c29tZXNh", 64) + "$" + key,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := password.RoundTrip(s)
			require.ErrorIs(t, err, password.ErrInvalidHash)
		})
	}
}

func TestPHCAcceptsTheBounds(t *testing.T) {
	t.Parallel()

	salt8 := []byte("somesalt")

	for name, s := range map[string]string{
		"8 KiB per lane, 8-byte salt, 16-byte key": phcString("pw", 16, 1, 2, salt8, 16),
		"16 iterations and a 64-byte key":          phcString("pw", 8, 16, 1, salt8, 64),
		"a 64-byte salt":                           phcString("pw", 8, 1, 1, bytes.Repeat([]byte("s"), 64), 32),
		"a zero-free multi-digit parameter":        phcString("pw", 100, 10, 1, salt8, 32),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := password.RoundTrip(s)
			require.NoError(t, err)
			assert.Equal(t, s, got)
		})
	}
}
