package crypt_test

import (
	"context"
	"crypto"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/crypt"
)

// The HKDF info strings, repeated here so a change to the package's wire constants fails the forging tests.
const (
	infoEncrypt = "go.saifmahmud.name/pkg/crypt encrypt"
	infoSign    = "go.saifmahmud.name/pkg/crypt sign"
)

// key returns a 32-byte key made of c.
func key(c string) string {
	return strings.Repeat(c, 32)
}

// literals returns keys as literal config values.
func literals(keys ...string) []configvalue.Bytes {
	values := make([]configvalue.Bytes, len(keys))

	for i, k := range keys {
		values[i] = configvalue.Literal([]byte(k))
	}

	return values
}

// keyFile writes contents to a new file and returns a config value backed by it, and its path.
func keyFile(t *testing.T, contents string) (configvalue.Bytes, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "key")

	writeKey(t, path, contents)

	var v configvalue.Bytes

	require.NoError(t, v.UnmarshalText([]byte("file://"+path)))

	return v, path
}

// writeKey replaces the file at path with contents.
func writeKey(t *testing.T, path, contents string) {
	t.Helper()

	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))
}

// newKeyring builds a Keyring over the literal keys.
func newKeyring(t *testing.T, keys ...string) *crypt.Keyring {
	t.Helper()

	k, err := crypt.New(crypt.Params{
		Config: crypt.Config{Keys: literals(keys...)},
		Logger: slog.New(slog.DiscardHandler),
	})
	require.NoError(t, err)

	return k
}

// reloading builds a Keyring over keys that checks its key files at every use, logging to logger.
func reloading(t *testing.T, logger *slog.Logger, keys ...configvalue.Bytes) *crypt.Keyring {
	t.Helper()

	k, err := crypt.NewWithInterval(crypt.Params{Config: crypt.Config{Keys: keys}, Logger: logger}, time.Nanosecond)
	require.NoError(t, err)

	return k
}

// clock is a test clock a Keyring reads through crypt.SetNow.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

// withClock makes k read the time from a new clock starting at a fixed time, and returns it.
func withClock(k *crypt.Keyring) *clock {
	c := &clock{now: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)}

	crypt.SetNow(k, c.Now)

	return c
}

// Now returns the clock's time.
func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

// Advance moves the clock on by d.
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(d)
}

// recorder is a slog.Handler keeping every record.
type recorder struct {
	mu      sync.Mutex
	records []slog.Record
}

// Enabled reports true for every level.
func (*recorder) Enabled(context.Context, slog.Level) bool {
	return true
}

// Handle keeps r.
func (h *recorder) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.records = append(h.records, r.Clone())

	return nil
}

// WithAttrs returns h; the tests read only records' own attributes.
func (h *recorder) WithAttrs([]slog.Attr) slog.Handler {
	return h
}

// WithGroup returns h.
func (h *recorder) WithGroup(string) slog.Handler {
	return h
}

// errorsAt returns the error attribute of every record at level.
func (h *recorder) errorsAt(level slog.Level) []error {
	h.mu.Lock()
	defer h.mu.Unlock()

	var errs []error

	for _, r := range h.records {
		if r.Level != level {
			continue
		}

		r.Attrs(func(a slog.Attr) bool {
			if err, ok := a.Value.Any().(error); ok && a.Key == "error" {
				errs = append(errs, err)
			}

			return true
		})
	}

	return errs
}

// derived returns the subkey the package derives from k under info, and its kid.
func derived(t *testing.T, k, info string) ([]byte, string) {
	t.Helper()

	sub, err := hkdf.Key(sha256.New, []byte(k), nil, info, 32)
	require.NoError(t, err)

	jwkKey, err := jwk.Import(sub)
	require.NoError(t, err)

	thumbprint, err := jwkKey.Thumbprint(crypto.SHA256)
	require.NoError(t, err)

	return sub, base64.RawURLEncoding.EncodeToString(thumbprint)
}

// header returns the protected header of a compact JWE or JWS.
func header(t *testing.T, compact string) map[string]any {
	t.Helper()

	encoded, _, _ := strings.Cut(compact, ".")

	return decoded(t, encoded)
}

// decoded returns a base64url segment holding a JSON object, decoded.
func decoded(t *testing.T, encoded string) map[string]any {
	t.Helper()

	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	require.NoError(t, err)

	var m map[string]any

	require.NoError(t, json.Unmarshal(raw, &m))

	return m
}

// segment returns a base64url segment of v encoded as JSON.
func segment(t *testing.T, v any) string {
	t.Helper()

	raw, err := json.Marshal(v)
	require.NoError(t, err)

	return base64.RawURLEncoding.EncodeToString(raw)
}

// changedLast returns compact once for each other base64url character the last one of its segment i can be.
func changedLast(compact string, i int) []string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

	parts := strings.Split(compact, ".")
	original := parts[i]

	var changed []string

	for _, c := range alphabet {
		if parts[i] = original[:len(original)-1] + string(c); parts[i] != original {
			changed = append(changed, strings.Join(parts, "."))
		}
	}

	return changed
}

// flip returns s with the byte at i replaced by another base64url character.
func flip(s string, i int) string {
	b := []byte(s)

	if b[i] == 'A' {
		b[i] = 'B'
	} else {
		b[i] = 'A'
	}

	return string(b)
}
