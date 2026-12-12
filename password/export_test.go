package password

// SetDerive replaces h's key derivation, for tests that count or hold derivations.
func SetDerive(
	h *Hasher,
	derive func(password, salt []byte, iterations, memoryKiB uint32, lanes uint8, keyLen uint32) []byte,
) {
	h.derive = derive
}

// RoundTrip decodes s as a stored hash and encodes it again.
func RoundTrip(s string) (string, error) {
	h, err := decode(s)
	if err != nil {
		return "", err
	}

	return h.encode(), nil
}
