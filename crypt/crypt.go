// Package crypt encrypts values a service reads back and signs values it later trusts, under keys the operator lists
// and rotates, each value bound to the purpose it was made for.
package crypt

import (
	"crypto"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"log/slog"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwk"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalue"
)

// minKeySize is the fewest bytes a listed key may hold.
const minKeySize = 32

// subkeySize is the size of each derived key: AES-256 key wrap's and HMAC-SHA256's.
const subkeySize = 32

// The HKDF info strings deriving each listed key's subkeys. They're wire constants: changing either, under any import
// path, makes every issued value unreadable.
const (
	infoEncrypt = "go.saifmahmud.name/pkg/crypt encrypt"
	infoSign    = "go.saifmahmud.name/pkg/crypt sign"
)

// Keyring encrypts, decrypts, signs and verifies under the configured keys: the first encrypts and signs, every key
// decrypts and verifies. Keys given as files are re-read at most once per configvalue.DefaultInterval, as their files
// rotate; a rotated set holding a short key is rejected and logged, and the keys in use stay in use. It's safe for
// concurrent use.
type Keyring struct {
	keys *configvalue.Reloader[*keySet]
	now  func() time.Time
}

// Params is [New]'s input.
type Params struct {
	fx.In

	// Config holds the keys.
	Config Config

	// Logger receives the keys' load and reload records.
	Logger *slog.Logger
}

// Opened is what [Keyring.Decrypt], [Keyring.Verify] and their typed forms return.
type Opened[T any] struct {
	// Value is the decrypted plaintext or the verified payload.
	Value T

	// Previous reports that a key other than the first opened the value, so the caller can re-encrypt or re-issue it
	// under the current key.
	Previous bool
}

// New returns a Keyring over Config's keys. It fails with [ErrNoKeys] for a Config without keys, with [ErrShortKey]
// for a key under 32 bytes, with [configvalue.ErrUnset] for an empty key entry, and with configvalue's errors for a
// key file it can't read.
func New(p Params) (*Keyring, error) {
	return newKeyring(p, configvalue.DefaultInterval)
}

// newKeyring returns a Keyring whose key files are checked at most once per interval.
func newKeyring(p Params, interval time.Duration) (*Keyring, error) {
	sources := make([]configvalue.Source, len(p.Config.Keys))

	for i, k := range p.Config.Keys {
		sources[i] = k
	}

	keys, err := configvalue.Open(parseKeys, configvalue.Options[*keySet]{
		Name:     "crypt keys",
		Logger:   p.Logger,
		Interval: interval,
	}, sources...)
	if err != nil {
		return nil, fmt.Errorf("opening crypt keys: %w", err)
	}

	return &Keyring{keys: keys, now: time.Now}, nil
}

// subkey is one key derived from a listed key, with its kid.
type subkey struct {
	kid string
	key []byte
}

// keySet is the subkeys derived from the listed keys, in list order, with each kid's position.
type keySet struct {
	encrypt  []subkey
	sign     []subkey
	encrypts map[string]int
	signs    map[string]int
}

// parseKeys derives each key's subkeys, failing for no keys or for one under minKeySize bytes.
func parseKeys(contents [][]byte) (*keySet, error) {
	if len(contents) == 0 {
		return nil, ErrNoKeys
	}

	ks := &keySet{
		encrypt:  make([]subkey, len(contents)),
		sign:     make([]subkey, len(contents)),
		encrypts: make(map[string]int, len(contents)),
		signs:    make(map[string]int, len(contents)),
	}

	for i, key := range contents {
		if len(key) < minKeySize {
			return nil, fmt.Errorf("%w: key %d", ErrShortKey, i)
		}

		var err error

		if ks.encrypt[i], err = derive(key, infoEncrypt); err != nil {
			return nil, err
		}

		if ks.sign[i], err = derive(key, infoSign); err != nil {
			return nil, err
		}

		// A key listed twice keeps its first position.
		if _, ok := ks.encrypts[ks.encrypt[i].kid]; !ok {
			ks.encrypts[ks.encrypt[i].kid] = i
		}

		if _, ok := ks.signs[ks.sign[i].kid]; !ok {
			ks.signs[ks.sign[i].kid] = i
		}
	}

	return ks, nil
}

// derive expands key with HKDF-SHA256 under info into a subkey, identified by its RFC 7638 thumbprint as an oct JWK.
func derive(key []byte, info string) (subkey, error) {
	derived, err := hkdf.Key(sha256.New, key, nil, info, subkeySize)
	if err != nil {
		return subkey{}, fmt.Errorf("deriving crypt key: %w", err)
	}

	jwkKey, err := jwk.Import(derived)
	if err != nil {
		return subkey{}, fmt.Errorf("importing crypt key: %w", err)
	}

	thumbprint, err := jwkKey.Thumbprint(crypto.SHA256)
	if err != nil {
		return subkey{}, fmt.Errorf("computing crypt key thumbprint: %w", err)
	}

	return subkey{kid: base64.RawURLEncoding.EncodeToString(thumbprint), key: derived}, nil
}

// lookup returns the subkey kid names among keys and whether it's not the first, reporting whether there is one.
func lookup(keys []subkey, index map[string]int, kid string) (subkey, bool, bool) {
	i, ok := index[kid]

	if !ok {
		return subkey{}, false, false
	}

	return keys[i], i > 0, true
}

// checkPurpose fails with ErrInvalidPurpose for an empty purpose.
func checkPurpose(purpose string) error {
	if purpose == "" {
		return ErrInvalidPurpose
	}

	return nil
}
