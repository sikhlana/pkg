package password

import (
	"encoding/base64"
	"strconv"
	"strings"
)

const (
	// prefix opens every hash this package writes and reads: argon2id, version 19 (0x13).
	prefix = "$argon2id$v=19$"

	// maxIterations, maxMemoryKiB and minMemoryKiBPerLane bound a stored hash's cost, far above any sane config, so a
	// corrupt or hostile hash can't make one verification take minutes or gigabytes.
	maxIterations       = 16
	maxMemoryKiB        = 1 << 20
	minMemoryKiBPerLane = 8

	// minSaltBytes is RFC 9106's minimum salt and maxSaltBytes keeps an outsized one from being hashed; minKeyBytes and
	// maxKeyBytes keep a truncated key from matching wrong passwords and an outsized one from being derived.
	minSaltBytes = 8
	maxSaltBytes = 64
	minKeyBytes  = 16
	maxKeyBytes  = 64

	// maxHashBytes is well above the longest hash within the bounds, so a huge stored string is refused before it's
	// decoded.
	maxHashBytes = 512
)

// phc is an argon2id hash in its PHC string form: $argon2id$v=19$m=<KiB>,t=<iterations>,p=<lanes>$<salt>$<key>.
type phc struct {
	memoryKiB  uint32
	iterations uint32
	lanes      uint8
	salt       []byte
	key        []byte
}

// encode returns h as a PHC string.
func (h phc) encode() string {
	var b strings.Builder

	b.WriteString(prefix)
	b.WriteString("m=")
	b.WriteString(strconv.FormatUint(uint64(h.memoryKiB), 10))
	b.WriteString(",t=")
	b.WriteString(strconv.FormatUint(uint64(h.iterations), 10))
	b.WriteString(",p=")
	b.WriteString(strconv.FormatUint(uint64(h.lanes), 10))
	b.WriteByte('$')
	b.WriteString(base64.RawStdEncoding.EncodeToString(h.salt))
	b.WriteByte('$')
	b.WriteString(base64.RawStdEncoding.EncodeToString(h.key))

	return b.String()
}

// decode parses s, failing with [ErrInvalidHash] unless it is a PHC string of exactly the form encode writes, at most
// 512 bytes long, with every field inside the bounds a stored hash may hold.
func decode(s string) (phc, error) {
	if len(s) > maxHashBytes || strings.ContainsAny(s, "\r\n") {
		return phc{}, ErrInvalidHash
	}

	rest, ok := strings.CutPrefix(s, prefix)

	if !ok {
		return phc{}, ErrInvalidHash
	}

	params, rest, ok := strings.Cut(rest, "$")

	if !ok {
		return phc{}, ErrInvalidHash
	}

	salt, key, ok := strings.Cut(rest, "$")

	if !ok {
		return phc{}, ErrInvalidHash
	}

	h, err := decodeParams(params)
	if err != nil {
		return phc{}, err
	}

	// Unpadded standard base64 that refuses padding and stray trailing bits. It still skips CR and LF, refused above.
	b64 := base64.RawStdEncoding.Strict()

	if h.salt, err = b64.DecodeString(salt); err != nil {
		return phc{}, ErrInvalidHash
	}

	if h.key, err = b64.DecodeString(key); err != nil {
		return phc{}, ErrInvalidHash
	}

	if !h.inBounds() {
		return phc{}, ErrInvalidHash
	}

	return h, nil
}

// decodeParams parses m=<KiB>,t=<iterations>,p=<lanes>, in that order and nothing else, into a phc without salt or
// key.
func decodeParams(s string) (phc, error) {
	m, rest, ok := strings.Cut(s, ",")

	if !ok {
		return phc{}, ErrInvalidHash
	}

	t, p, ok := strings.Cut(rest, ",")

	if !ok {
		return phc{}, ErrInvalidHash
	}

	memory, err := decodeParam(m, "m=", 32)
	if err != nil {
		return phc{}, err
	}

	passes, err := decodeParam(t, "t=", 32)
	if err != nil {
		return phc{}, err
	}

	threads, err := decodeParam(p, "p=", 8)
	if err != nil {
		return phc{}, err
	}

	return phc{
		memoryKiB:  uint32(memory), //nolint:gosec // parsed into 32 bits
		iterations: uint32(passes), //nolint:gosec // parsed into 32 bits
		lanes:      uint8(threads), //nolint:gosec // parsed into 8 bits
	}, nil
}

// decodeParam parses one <name>=<decimal> field that fits in bits, refusing the leading zeros PHC forbids.
func decodeParam(s, name string, bits int) (uint64, error) {
	digits, ok := strings.CutPrefix(s, name)

	if !ok || len(digits) > 1 && digits[0] == '0' {
		return 0, ErrInvalidHash
	}

	v, err := strconv.ParseUint(digits, 10, bits)
	if err != nil {
		return 0, ErrInvalidHash
	}

	return v, nil
}

// inBounds reports whether every field of h is one a stored hash may hold: one that x/crypto derives without
// panicking, at a bounded cost, into a key long enough not to match wrong passwords.
func (h phc) inBounds() bool {
	return h.iterations >= 1 && h.iterations <= maxIterations &&
		h.lanes >= 1 &&
		h.memoryKiB >= minMemoryKiBPerLane*uint32(h.lanes) && h.memoryKiB <= maxMemoryKiB &&
		len(h.salt) >= minSaltBytes && len(h.salt) <= maxSaltBytes &&
		len(h.key) >= minKeyBytes && len(h.key) <= maxKeyBytes
}
