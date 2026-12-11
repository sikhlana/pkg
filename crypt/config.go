package crypt

import "go.saifmahmud.name/pkg/config/configvalue"

// Config is the operator's encryption and signing keys.
type Config struct {
	// Keys are the keys, each a literal or a file: URI, used byte for byte as given and at least 32 bytes long. The
	// first encrypts and signs; every key decrypts and verifies.
	Keys []configvalue.Bytes `mapstructure:"keys" validate:"required,min=1"`
}
