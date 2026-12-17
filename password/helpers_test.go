package password_test

import (
	"encoding/base64"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/argon2"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/password"
)

// small and fast are a cost inside the stored-hash bounds that keeps the suite fast: 64 KiB, 1 iteration, 1 lane.
var (
	small = password.Config{Memory: 64 << 10}
	fast  = password.Settings{Iterations: 1, Parallelism: 1}
)

// newHasher returns a Hasher over cfg and s, failing the test if New refuses them.
func newHasher(t *testing.T, cfg password.Config, s password.Settings) *password.Hasher {
	t.Helper()

	h, err := password.New(cfg, s)
	require.NoError(t, err)

	return h
}

// configKeys returns every key t's fields decode from, as configvalidator names them, beneath prefix.
func configKeys(t reflect.Type, prefix string) []string {
	var keys []string

	for f := range t.Fields() {
		segment, ok := configvalidator.KeySegment(f)

		if !ok {
			continue
		}

		key := prefix

		if segment != "" {
			key = strings.TrimPrefix(prefix+"."+segment, ".")
		}

		if f.Type.Kind() == reflect.Struct && !configvalidator.DecodesText(f.Type) {
			keys = append(keys, configKeys(f.Type, key)...)

			continue
		}

		keys = append(keys, key)
	}

	return keys
}

// hash hashes pw with h, failing the test on error.
func hash(t *testing.T, h *password.Hasher, pw string) string {
	t.Helper()

	s, err := h.Hash(t.Context(), pw)
	require.NoError(t, err)

	return s
}

// phcString builds an argon2id PHC string by hand, deriving a keyLen-byte key for pw.
func phcString(pw string, memoryKiB, iterations uint32, lanes uint8, salt []byte, keyLen uint32) string {
	key := argon2.IDKey([]byte(pw), salt, iterations, memoryKiB, lanes, keyLen)

	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", memoryKiB, iterations, lanes, b64(salt), b64(key))
}

// b64 encodes b as a PHC string does: unpadded standard base64.
func b64(b []byte) string {
	return base64.RawStdEncoding.EncodeToString(b)
}

// countDerivations makes h count its derivations into n, deriving as argon2 does.
func countDerivations(h *password.Hasher, n *int) {
	password.SetDerive(h, func(pw, salt []byte, iterations, memoryKiB uint32, lanes uint8, keyLen uint32) []byte {
		*n++

		return argon2.IDKey(pw, salt, iterations, memoryKiB, lanes, keyLen)
	})
}
