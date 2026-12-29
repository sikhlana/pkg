package crypt

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"slices"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwe"
)

// headerPurpose is the private protected-header parameter carrying an encrypted value's purpose.
const headerPurpose = "pur"

// strictBase64 is unpadded base64url that rejects a last character with bits set past the data.
var strictBase64 = base64.RawURLEncoding.Strict()

// Encrypt returns plaintext encrypted under the first key for purpose, as a compact JWE (A256KW, A256GCM) naming the
// key in its kid header and the purpose in its pur header. Every call wraps a fresh content key, so encrypting the
// same plaintext twice gives different values. It fails with [ErrInvalidPurpose] for an empty purpose.
func (k *Keyring) Encrypt(ctx context.Context, purpose string, plaintext []byte) ([]byte, error) {
	if err := checkPurpose(purpose); err != nil {
		return nil, err
	}

	key := k.keys.Get(ctx).encrypt[0]
	headers := jwe.NewHeaders()

	if err := headers.Set(jwe.KeyIDKey, key.kid); err != nil {
		return nil, fmt.Errorf("setting kid header: %w", err)
	}

	if err := headers.Set(headerPurpose, purpose); err != nil {
		return nil, fmt.Errorf("setting purpose header: %w", err)
	}

	value, err := jwe.Encrypt(plaintext,
		jwe.WithKey(jwa.A256KW(), key.key),
		jwe.WithContentEncryption(jwa.A256GCM()),
		jwe.WithProtectedHeaders(headers),
		jwe.WithCompact(),
	)
	if err != nil {
		return nil, fmt.Errorf("encrypting value: %w", err)
	}

	return value, nil
}

// Decrypt returns the plaintext of a value [Keyring.Encrypt] made for purpose under any listed key, reporting whether
// the key was a previous one. It fails with [ErrInvalidPurpose] for an empty purpose, and with [ErrInvalid] for a
// value that isn't a compact JWE, carries a protected header other than alg A256KW, enc A256GCM, kid and pur, names
// another purpose or a key not in the list, or was changed. The headers are checked before anything is decrypted.
func (k *Keyring) Decrypt(ctx context.Context, purpose string, value []byte) (Opened[[]byte], error) {
	if err := checkPurpose(purpose); err != nil {
		return Opened[[]byte]{}, err
	}

	if !isCompact(value, 5) {
		return Opened[[]byte]{}, ErrInvalid
	}

	kp := &encryptKeyProvider{keys: k.keys.Get(ctx), purpose: purpose}

	plaintext, err := jwe.Decrypt(value, jwe.WithKeyProvider(kp))
	if err != nil {
		return Opened[[]byte]{}, ErrInvalid
	}

	return Opened[[]byte]{Value: plaintext, Previous: kp.previous}, nil
}

// encryptKeyProvider hands jwe.Decrypt the listed encryption key a value's kid names, once its headers pass
// pinnedEncryptHeaders for the purpose, and records whether the key was a previous one. jwe.Decrypt asks for keys
// before it unwraps or decrypts anything, so a value failing either check is never decrypted.
type encryptKeyProvider struct {
	keys     *keySet
	purpose  string
	previous bool
}

// FetchKeys sends the key msg's kid names to sink, failing with ErrInvalid for headers Encrypt doesn't make for the
// purpose or a kid not in the list.
func (p *encryptKeyProvider) FetchKeys(_ context.Context, sink jwe.KeySink, _ jwe.Recipient, msg *jwe.Message) error {
	kid, ok := pinnedEncryptHeaders(msg, p.purpose)

	if !ok {
		return ErrInvalid
	}

	key, previous, ok := lookup(p.keys.encrypt, p.keys.encrypts, kid)

	if !ok {
		return ErrInvalid
	}

	p.previous = previous

	sink.Key(jwa.A256KW(), key.key)

	return nil
}

// pinnedEncryptHeaders returns msg's kid when its protected headers are exactly the ones an encrypted value for
// purpose carries, with the algorithms Encrypt uses, reporting whether they are. A compact JWE has no other headers.
func pinnedEncryptHeaders(msg *jwe.Message, purpose string) (string, bool) {
	h := msg.ProtectedHeaders()
	names := h.Keys()
	want := [...]string{jwe.AlgorithmKey, jwe.ContentEncryptionKey, jwe.KeyIDKey, headerPurpose}

	slices.Sort(names)

	if !slices.Equal(names, want[:]) {
		return "", false
	}

	alg, _ := h.Algorithm()
	enc, _ := h.ContentEncryption()
	kid, _ := h.KeyID()

	var pur string

	if err := h.Get(headerPurpose, &pur); err != nil {
		return "", false
	}

	if alg.String() != jwa.A256KW().String() || enc.String() != jwa.A256GCM().String() || pur != purpose {
		return "", false
	}

	return kid, true
}

// isCompact reports whether value is a compact serialisation of parts base64url segments, each as isEncoded wants it:
// only the base64url alphabet and the dots between them, so no JSON serialisation gets through.
func isCompact(value []byte, parts int) bool {
	segments := 0

	for segment := range bytes.SplitSeq(value, []byte(".")) {
		if !isEncoded(segment) {
			return false
		}

		segments++
	}

	return segments == parts
}

// isEncoded reports whether segment is base64url exactly as an encoder writes it. The last character can have bits
// left over after the data, which an encoder leaves zero and jwx's decoder ignores, so without this check a segment
// with that character changed would still open.
func isEncoded(segment []byte) bool {
	for _, c := range segment {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}

	// Only a final group of fewer than four characters has bits left over.
	var decoded [2]byte

	_, err := strictBase64.Decode(decoded[:], segment[len(segment)-len(segment)%4:])

	return err == nil
}
