package crypt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jws"
	"github.com/lestrrat-go/jwx/v3/jwt"
)

// claimPayload is the private claim carrying a token's payload, base64-encoded.
const claimPayload = "dat"

// typeJWT is the typ header jwx gives every signed JWT.
const typeJWT = "JWT"

// Sign returns payload signed under the first key for purpose, as a compact JWS (HS256) over a JWT whose aud is the
// purpose and whose dat claim is the payload, naming the key in its kid header. A positive ttl sets exp to now plus
// ttl, rounded up to the whole second; a ttl of zero signs a token that never expires. The token carries no iat or
// nbf. Anyone can read the payload; only the keyring can change it. It fails with [ErrInvalidPurpose] for an empty
// purpose, and with [ErrNegativeLifetime] for a ttl below zero, signing nothing.
func (k *Keyring) Sign(ctx context.Context, purpose string, payload []byte, ttl time.Duration) (string, error) {
	if err := checkPurpose(purpose); err != nil {
		return "", err
	}

	if err := checkLifetime(ttl); err != nil {
		return "", err
	}

	b := jwt.NewBuilder().
		Audience([]string{purpose}).
		Claim(claimPayload, base64.StdEncoding.EncodeToString(payload))

	if ttl > 0 {
		b = b.Expiration(roundUp(k.now().Add(ttl)))
	}

	tok, err := b.Build()
	if err != nil {
		return "", fmt.Errorf("building token: %w", err)
	}

	key := k.keys.Get(ctx).sign[0]
	headers := jws.NewHeaders()

	if err = headers.Set(jws.KeyIDKey, key.kid); err != nil {
		return "", fmt.Errorf("setting kid header: %w", err)
	}

	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.HS256(), key.key, jws.WithProtectedHeaders(headers)))
	if err != nil {
		return "", fmt.Errorf("signing token: %w", err)
	}

	return string(signed), nil
}

// Verify returns the payload of a token [Keyring.Sign] made for purpose under any listed key, reporting whether the
// key was a previous one. It checks in a fixed order: the headers, the key and the signature, then the purpose, then
// the expiry, so an expired token for another purpose fails as invalid. It fails with [ErrInvalidPurpose] for an
// empty purpose; with [ErrInvalid] for a token that isn't a compact JWS, carries a protected header other than alg
// HS256, kid and typ JWT, names a key not in the list, was changed, or was made for another purpose; and with
// [ErrExpired] for a genuine token for purpose whose expiry has passed.
func (k *Keyring) Verify(ctx context.Context, purpose, token string) (Opened[[]byte], error) {
	if err := checkPurpose(purpose); err != nil {
		return Opened[[]byte]{}, err
	}

	raw := []byte(token)

	if !isCompact(raw, 3) {
		return Opened[[]byte]{}, ErrInvalid
	}

	kp := &signKeyProvider{keys: k.keys.Get(ctx)}

	claims, err := jws.Verify(raw, jws.WithCompact(), jws.WithKeyProvider(kp))
	if err != nil {
		return Opened[[]byte]{}, ErrInvalid
	}

	// The signature is verified, so the claims are decoded without jwt.Parse, which would parse and verify again.
	tok := jwt.New()

	if err = json.Unmarshal(claims, tok); err != nil {
		return Opened[[]byte]{}, ErrInvalid
	}

	if aud, _ := tok.Audience(); !slices.Equal(aud, []string{purpose}) {
		return Opened[[]byte]{}, ErrInvalid
	}

	if err = jwt.Validate(tok, jwt.WithClock(jwt.ClockFunc(k.now))); err != nil {
		if errors.Is(err, jwt.TokenExpiredError()) {
			return Opened[[]byte]{}, ErrExpired
		}

		return Opened[[]byte]{}, ErrInvalid
	}

	var encoded string

	if err = tok.Get(claimPayload, &encoded); err != nil {
		return Opened[[]byte]{}, ErrInvalid
	}

	payload, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return Opened[[]byte]{}, ErrInvalid
	}

	return Opened[[]byte]{Value: payload, Previous: kp.previous}, nil
}

// signKeyProvider hands jws.Verify the listed signing key a token's kid names, once its headers pass
// pinnedSignHeaders, and records whether the key was a previous one. A token failing either gets no key, so its
// signature is never checked.
type signKeyProvider struct {
	keys     *keySet
	previous bool
}

// FetchKeys sends the key sig's kid names to sink, failing with ErrInvalid for headers Sign doesn't make or a kid
// not in the list.
func (p *signKeyProvider) FetchKeys(_ context.Context, sink jws.KeySink, sig *jws.Signature, _ *jws.Message) error {
	kid, ok := pinnedSignHeaders(sig)

	if !ok {
		return ErrInvalid
	}

	key, previous, ok := lookup(p.keys.sign, p.keys.signs, kid)

	if !ok {
		return ErrInvalid
	}

	p.previous = previous

	sink.Key(jwa.HS256(), key.key)

	return nil
}

// pinnedSignHeaders returns sig's kid when its protected headers are exactly the ones a token carries, with the
// algorithm and type Sign uses, reporting whether they are. A compact JWS has one signature and no other headers.
func pinnedSignHeaders(sig *jws.Signature) (string, bool) {
	h := sig.ProtectedHeaders()
	names := h.Keys()
	want := [...]string{jws.AlgorithmKey, jws.KeyIDKey, jws.TypeKey}

	slices.Sort(names)

	if !slices.Equal(names, want[:]) {
		return "", false
	}

	alg, _ := h.Algorithm()
	typ, _ := h.Type()
	kid, _ := h.KeyID()

	if alg.String() != jwa.HS256().String() || typ != typeJWT {
		return "", false
	}

	return kid, true
}

// checkLifetime fails with ErrNegativeLifetime for a ttl below zero.
func checkLifetime(ttl time.Duration) error {
	if ttl < 0 {
		return ErrNegativeLifetime
	}

	return nil
}

// roundUp returns t rounded up to the whole second.
func roundUp(t time.Time) time.Time {
	if r := t.Truncate(time.Second); !r.Equal(t) {
		return r.Add(time.Second)
	}

	return t
}
