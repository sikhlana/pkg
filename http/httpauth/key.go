package httpauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"math/big"
	"strings"
)

const (
	// keyBase is the base a key's characters are written in: the digits, then a-z, then A-Z.
	keyBase = 62

	// keyEntropyLength is the random characters a key holds after its prefix, about 178 bits.
	keyEntropyLength = 30

	// keyChecksumLength is the characters of a key's checksum, which ends it.
	keyChecksumLength = 6

	// keyBodyLength is the characters of a key after its prefix and underscore.
	keyBodyLength = keyEntropyLength + keyChecksumLength

	// hintLength is the characters at the end of a key its hint shows.
	hintLength = 4

	// maxPrefixLength is the most characters a prefix holds.
	maxPrefixLength = 32

	// keySchemePrefix starts the name of a key authenticator's security scheme, followed by the key's prefix.
	keySchemePrefix = "key."
)

// KeyFormat generates and recognises access keys under one prefix: the prefix, an underscore, 30 random base62
// characters, and the base62 CRC32 (IEEE) of everything before it, zero-padded to 6 characters. A distinctive prefix
// and the checksum let secret scanners recognise a leaked key, and let [Keys] refuse a mistyped one without a lookup.
// Build one with [NewKeyFormat].
type KeyFormat struct {
	prefix string
}

// NewKeyFormat returns the format of keys under prefix. It fails with [ErrInvalidPrefix] for a prefix that isn't a
// lowercase letter followed by lowercase letters, digits and single underscores, ending in a letter or a digit, at
// most 32 characters. A key's random part never holds an underscore, so prefixes such as acme and acme_pat never
// match each other's keys.
func NewKeyFormat(prefix string) (KeyFormat, error) {
	if !validPrefix(prefix) {
		return KeyFormat{}, fmt.Errorf("%w: %q", ErrInvalidPrefix, prefix)
	}

	return KeyFormat{prefix: prefix}, nil
}

// Key is an access key [KeyFormat.Generate] made.
type Key struct {
	// Token is the key itself, such as acme_pat_7Hq2...0aZ9kQ. Show it to its owner once and never store it.
	Token string

	// Hash is the key's SHA-256, what the app stores and its lookup finds the key's row by.
	Hash KeyHash

	// Hint is the prefix, "_..." and the key's last 4 characters, such as acme_pat_...Z9kQ, which tells a user which
	// key a row is while leaving over 150 of the key's bits unknown.
	Hint string
}

// KeyHash is the SHA-256 of a whole access key. Store it in a unique column and look keys up by it: 178 random bits
// can't be brute-forced, so a fast unsalted hash is enough, and it makes the lookup one indexed query.
type KeyHash [sha256.Size]byte

// Generate returns a new key, drawing its random part from crypto/rand.
func (f KeyFormat) Generate() Key {
	bound := new(big.Int).Exp(big.NewInt(keyBase), big.NewInt(keyEntropyLength), nil)

	// crypto/rand's Reader never fails: its Read crashes the program rather than return an error.
	n, _ := rand.Int(rand.Reader, bound)

	head := f.prefix + "_" + pad(n.Text(keyBase), keyEntropyLength)
	token := head + checksum(head)

	return Key{
		Token: token,
		Hash:  sha256.Sum256([]byte(token)),
		Hint:  f.prefix + "_..." + token[len(token)-hintLength:],
	}
}

// Keys returns an authenticator of keys in format, which matches exactly the format's prefix, an underscore and 36
// base62 characters. It checks a key's checksum, refusing a key whose checksum doesn't match without calling lookup,
// then calls lookup with the key's [KeyHash] and returns what it returns. lookup refuses a key with an error matching
// [ErrInvalidToken], such as one wrapping sql.ErrNoRows for an unknown, revoked or expired key; any other error fails
// the request unchanged. Its security scheme is key.<prefix>, an HTTP bearer scheme with the prefix as its bearer
// format.
func Keys[T any](format KeyFormat, lookup func(ctx context.Context, h KeyHash) (T, error)) Authenticator[T] {
	// A scheme of strings always encodes.
	scheme, _ := json.Marshal(bearerScheme{Type: "http", Scheme: "bearer", BearerFormat: format.prefix})

	return &keyAuthenticator[T]{format: format, lookup: lookup, scheme: scheme}
}

// keyAuthenticator is the Authenticator Keys returns.
type keyAuthenticator[T any] struct {
	format KeyFormat
	lookup func(ctx context.Context, h KeyHash) (T, error)
	scheme json.RawMessage
}

func (a *keyAuthenticator[T]) Matches(token string) bool {
	body, ok := strings.CutPrefix(token, a.format.prefix+"_")

	return ok && len(body) == keyBodyLength && isBase62(body)
}

func (a *keyAuthenticator[T]) Authenticate(ctx context.Context, token string) (T, error) {
	var zero T

	if !a.Matches(token) {
		return zero, ErrInvalidToken
	}

	head, sum := token[:len(token)-keyChecksumLength], token[len(token)-keyChecksumLength:]

	if checksum(head) != sum {
		return zero, fmt.Errorf("%w: checksum mismatch", ErrInvalidToken)
	}

	return a.lookup(ctx, sha256.Sum256([]byte(token)))
}

func (a *keyAuthenticator[T]) SecurityScheme() (string, json.RawMessage) {
	return keySchemePrefix + a.format.prefix, a.scheme
}

// bearerScheme is an OpenAPI Security Scheme Object for an HTTP bearer token of a format.
type bearerScheme struct {
	Type         string `json:"type"`
	Scheme       string `json:"scheme"`
	BearerFormat string `json:"bearerFormat"`
}

// checksum returns the IEEE CRC32 of head in base62, zero-padded to keyChecksumLength characters.
func checksum(head string) string {
	return pad(big.NewInt(int64(crc32.ChecksumIEEE([]byte(head)))).Text(keyBase), keyChecksumLength)
}

// pad returns s with zeros before it to make it n characters long.
func pad(s string, n int) string {
	return strings.Repeat("0", n-len(s)) + s
}

// isBase62 reports whether s holds only ASCII letters and digits.
func isBase62(s string) bool {
	for i := range len(s) {
		switch c := s[i]; {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		default:
			return false
		}
	}

	return true
}

// validPrefix reports whether p is a lowercase letter followed by lowercase letters, digits and single underscores,
// ending in a letter or a digit, at most maxPrefixLength characters.
func validPrefix(p string) bool {
	if p == "" || len(p) > maxPrefixLength || p[0] < 'a' || p[0] > 'z' || p[len(p)-1] == '_' {
		return false
	}

	for i := 1; i < len(p); i++ {
		switch c := p[i]; {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '_' && p[i-1] != '_':
		default:
			return false
		}
	}

	return true
}
