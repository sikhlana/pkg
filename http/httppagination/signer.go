package httppagination

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalue"
)

// minKeySize is the fewest bytes a signing key may hold: HMAC-SHA256's output size.
const minKeySize = sha256.Size

// Signer signs and verifies cursors with the configured keys: the first signs, every key verifies. Keys given as
// files are re-read at most once per configvalue.DefaultInterval, as their files rotate; a rotated set holding a
// short key is rejected, and the keys in use stay in use. It's safe for concurrent use, and one Signer serves every
// endpoint's key type.
type Signer struct {
	keys *configvalue.Reloader[[][]byte]
}

// Params is New's input.
type Params struct {
	fx.In

	// Config holds the signing keys.
	Config Config

	// Logger receives the keys' load and reload records.
	Logger *slog.Logger
}

// New returns a Signer over Config's keys. It fails with ErrNoKeys for a Config without keys, with ErrShortKey for a
// key under 32 bytes, and with configvalue's errors for a key file it can't read.
func New(p Params) (*Signer, error) {
	return newSigner(p, configvalue.DefaultInterval)
}

// newSigner returns a Signer whose key files are checked at most once per interval.
func newSigner(p Params, interval time.Duration) (*Signer, error) {
	sources := make([]configvalue.Source, len(p.Config.Keys))

	for i, k := range p.Config.Keys {
		sources[i] = k
	}

	keys, err := configvalue.Open(parseKeys, configvalue.Options[[][]byte]{
		Name:     "pagination signing keys",
		Logger:   p.Logger,
		Interval: interval,
	}, sources...)
	if err != nil {
		return nil, fmt.Errorf("opening signing keys: %w", err)
	}

	return &Signer{keys: keys}, nil
}

// parseKeys returns the keys as they are, failing for none or for one under minKeySize bytes.
func parseKeys(contents [][]byte) ([][]byte, error) {
	if len(contents) == 0 {
		return nil, ErrNoKeys
	}

	for i, key := range contents {
		if len(key) < minKeySize {
			return nil, fmt.Errorf("%w: key %d", ErrShortKey, i)
		}
	}

	return contents, nil
}

// sign returns msg's tag under the first key.
func (s *Signer) sign(ctx context.Context, msg []byte) []byte {
	return tag(s.keys.Get(ctx)[0], msg)
}

// verify reports whether tag is msg's tag under any key, comparing in constant time.
func (s *Signer) verify(ctx context.Context, msg, sum []byte) bool {
	for _, key := range s.keys.Get(ctx) {
		if hmac.Equal(tag(key, msg), sum) {
			return true
		}
	}

	return false
}

// tag returns msg's HMAC-SHA256 under key.
func tag(key, msg []byte) []byte {
	mac := hmac.New(sha256.New, key)

	mac.Write(msg)

	return mac.Sum(nil)
}
