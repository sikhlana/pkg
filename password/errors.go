package password

import "errors"

var (
	// ErrInvalidHash is a stored hash that isn't a well-formed argon2id PHC string of version 19, or whose parameters,
	// salt or key fall outside the bounds [Hasher.Verify] accepts. Nothing is derived from it.
	ErrInvalidHash = errors.New("invalid password hash")

	// ErrTooLong is a password longer than 1024 bytes. Nothing is hashed.
	ErrTooLong = errors.New("password too long")
)
