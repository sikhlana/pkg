package httppagination_test

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httppagination"
)

// scope is the listing the signer tests' cursors are bound to.
const scope = "/orders?status=open"

// encode signs a cursor at id with s, failing the test on an error.
func encode(t *testing.T, s *httppagination.Signer, id int) string {
	t.Helper()

	text, err := httppagination.EncodeCursor(t.Context(), s, scope, httppagination.Cursor[orderKey]{Key: at(id)})
	require.NoError(t, err)

	return text
}

// accepts reports whether s verifies text.
func accepts(t *testing.T, s *httppagination.Signer, text string) bool {
	t.Helper()

	_, err := httppagination.DecodeCursor[orderKey](t.Context(), s, scope, text)

	return err == nil
}

func TestNewWithoutKeys(t *testing.T) {
	_, err := httppagination.New(httppagination.Params{Logger: slog.New(slog.DiscardHandler)})

	require.ErrorIs(t, err, httppagination.ErrNoKeys)
}

func TestNewShortLiteral(t *testing.T) {
	_, err := httppagination.New(httppagination.Params{
		Config: httppagination.Config{Keys: literals(key("a"), "sixteen-byte-key")},
		Logger: slog.New(slog.DiscardHandler),
	})

	require.ErrorIs(t, err, httppagination.ErrShortKey)
}

func TestNewShortFile(t *testing.T) {
	file, _ := keyFile(t, "sixteen-byte-key")

	_, err := httppagination.New(httppagination.Params{
		Config: httppagination.Config{Keys: []configvalue.Bytes{file}},
		Logger: slog.New(slog.DiscardHandler),
	})

	require.ErrorIs(t, err, httppagination.ErrShortKey)
}

func TestNewUnreadableFile(t *testing.T) {
	var missing configvalue.Bytes

	require.NoError(t, missing.UnmarshalText([]byte("file://"+t.TempDir()+"/missing")))

	_, err := httppagination.New(httppagination.Params{
		Config: httppagination.Config{Keys: []configvalue.Bytes{missing}},
		Logger: slog.New(slog.DiscardHandler),
	})

	require.Error(t, err)
}

func TestKeyFileUsedByteForByte(t *testing.T) {
	file, _ := keyFile(t, key("a")+"\n")

	fromFile := reloading(t, file)

	assert.True(t, accepts(t, newSigner(t, key("a")+"\n"), encode(t, fromFile, 1)))
	assert.False(t, accepts(t, newSigner(t, key("a")), encode(t, fromFile, 1)))
}

func TestShortKeyRotatedIn(t *testing.T) {
	file, path := keyFile(t, key("a"))
	s := reloading(t, file)
	old := encode(t, s, 1)

	writeKey(t, path, "sixteen-byte-key")

	assert.True(t, accepts(t, s, old))
	assert.True(t, accepts(t, newSigner(t, key("a")), encode(t, s, 2)))
}

func TestKeyRotation(t *testing.T) {
	first, firstPath := keyFile(t, key("a"))
	second, secondPath := keyFile(t, key("b"))
	s := reloading(t, first, second)
	old := encode(t, s, 1)

	require.True(t, accepts(t, newSigner(t, key("a")), old))

	// The new key moves first; the old key stays listed.
	writeKey(t, firstPath, key("b"))
	writeKey(t, secondPath, key("a"))

	assert.True(t, accepts(t, s, old))

	rotated := encode(t, s, 2)

	assert.True(t, accepts(t, newSigner(t, key("b")), rotated))
	assert.False(t, accepts(t, newSigner(t, key("a")), rotated))

	// The old key is removed.
	writeKey(t, secondPath, key("c"))

	assert.False(t, accepts(t, s, old))
	assert.True(t, accepts(t, s, rotated))
}

func TestEveryKeyVerifies(t *testing.T) {
	text := encode(t, newSigner(t, key("b")), 1)

	assert.True(t, accepts(t, newSigner(t, key("a"), key("b")), text))
	assert.False(t, accepts(t, newSigner(t, key("a"), key("c")), text))
}
