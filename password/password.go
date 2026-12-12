// Package password hashes passwords with argon2id under operator-tuned parameters, verifies them, and reports when a
// hash should be redone under the current parameters.
package password

import (
	"context"
	"crypto/rand"
	"crypto/subtle"

	"go.uber.org/fx"
	"golang.org/x/crypto/argon2"
)

const (
	// maxPasswordBytes is the longest password hashed or verified, far above any real passphrase.
	maxPasswordBytes = 1024

	// saltBytes and keyBytes are the salt and key lengths of every hash this package makes.
	saltBytes = 16
	keyBytes  = 32
)

// deriveFunc derives an argon2id key, as [argon2.IDKey] does.
type deriveFunc func(password, salt []byte, iterations, memoryKiB uint32, lanes uint8, keyLen uint32) []byte

// Hasher hashes passwords with argon2id under its [Config]'s parameters and verifies them against stored hashes. At
// most [Config.MaxConcurrent] hashes and verifications run at once; further calls wait. Safe for concurrent use.
type Hasher struct {
	memoryKiB  uint32
	iterations uint32
	lanes      uint8
	slots      chan struct{}
	derive     deriveFunc
}

// Params is the input of [New].
type Params struct {
	fx.In

	// Config is the cost parameters and the concurrency cap, trusted as given. It must pass its validate tags; tests
	// may go below the memory floor for speed while keeping at least 8 KiB per lane, under which [Hasher.Verify]
	// refuses the hashes made.
	Config Config
}

// New returns a [Hasher] over p.Config's parameters, each zero resolved to its default. It trusts p.Config, which must
// pass its validate tags: a Config the validator never saw can make Hash panic or write hashes Verify refuses.
func New(p Params) *Hasher {
	return &Hasher{
		memoryKiB:  p.Config.memoryKiB(),
		iterations: p.Config.iterations(),
		lanes:      p.Config.parallelism(),
		slots:      make(chan struct{}, p.Config.maxConcurrent()),
		derive:     argon2.IDKey,
	}
}

// Result is what [Hasher.Verify] reports.
type Result struct {
	// Match reports that the password matches the hash.
	Match bool

	// NeedsRehash reports, on a match only, that the hash's memory, iterations or lanes differ from the configured
	// ones, or its salt isn't 16 bytes or its key 32, so the caller should hash the password again and store the new
	// hash.
	NeedsRehash bool
}

// Hash returns password's argon2id PHC string under the configured parameters, with a fresh random 16-byte salt and a
// 32-byte key, so hashing one password twice gives different strings. It fails with [ErrTooLong] for a password over
// 1024 bytes, and with ctx's error when ctx ends while it waits for a slot, hashing nothing either way.
func (h *Hasher) Hash(ctx context.Context, password string) (string, error) {
	if len(password) > maxPasswordBytes {
		return "", ErrTooLong
	}

	if err := h.acquire(ctx); err != nil {
		return "", err
	}

	defer h.release()

	salt := make([]byte, saltBytes)
	_, _ = rand.Read(salt) // crypto/rand.Read never fails; it crashes the program instead

	return phc{
		memoryKiB:  h.memoryKiB,
		iterations: h.iterations,
		lanes:      h.lanes,
		salt:       salt,
		key:        h.derive([]byte(password), salt, h.iterations, h.memoryKiB, h.lanes, keyBytes),
	}.encode(), nil
}

// Verify reports whether password matches hash, deriving with the hash's own parameters and salt and comparing in
// constant time. A wrong password is Match false with a nil error. It fails with [ErrTooLong] for a password over 1024
// bytes, with [ErrInvalidHash] for a hash that isn't a well-formed argon2id PHC string of version 19 or whose
// parameters, salt or key are out of bounds, and with ctx's error when ctx ends while it waits for a slot, deriving
// nothing in each case.
func (h *Hasher) Verify(ctx context.Context, password, hash string) (Result, error) {
	if len(password) > maxPasswordBytes {
		return Result{}, ErrTooLong
	}

	stored, err := decode(hash)
	if err != nil {
		return Result{}, err
	}

	if err = h.acquire(ctx); err != nil {
		return Result{}, err
	}

	defer h.release()

	key := h.derive([]byte(password), stored.salt, stored.iterations, stored.memoryKiB, stored.lanes,
		uint32(len(stored.key))) //nolint:gosec // decode bounds the key to 64 bytes

	if subtle.ConstantTimeCompare(key, stored.key) != 1 {
		return Result{}, nil
	}

	return Result{Match: true, NeedsRehash: !h.current(stored)}, nil
}

// current reports whether stored was made under h's parameters, salt length and key length.
func (h *Hasher) current(stored phc) bool {
	return stored.memoryKiB == h.memoryKiB &&
		stored.iterations == h.iterations &&
		stored.lanes == h.lanes &&
		len(stored.salt) == saltBytes &&
		len(stored.key) == keyBytes
}

// acquire takes a slot, or returns ctx's error when ctx has ended, before or while it waits, holding no slot then.
// select picks at random between ready cases, so ctx is checked on both sides of it.
func (h *Hasher) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	select {
	case h.slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}

	if err := ctx.Err(); err != nil {
		h.release()

		return err
	}

	return nil
}

// release frees the slot acquire took.
func (h *Hasher) release() {
	<-h.slots
}
