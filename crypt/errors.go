package crypt

import "errors"

var (
	// ErrNoKeys is building a [Keyring] from a [Config] without keys, which validating the Config reports under keys
	// instead.
	ErrNoKeys = errors.New("no crypt keys")

	// ErrShortKey is a key, given as a literal or read from its file, shorter than 32 bytes. It carries the key's
	// index in the list, counting from 0.
	ErrShortKey = errors.New("crypt key shorter than 32 bytes")

	// ErrInvalid is a value or token that is malformed, was changed, was made for another purpose, names a key not in
	// the list, or names a header or algorithm the [Keyring] doesn't make. It never says which.
	ErrInvalid = errors.New("invalid encrypted value or token")

	// ErrExpired is a genuine token, made for the purpose given, whose expiry has passed.
	ErrExpired = errors.New("token expired")

	// ErrInvalidPurpose is an operation given an empty purpose. Nothing is encrypted, signed, decrypted or verified.
	ErrInvalidPurpose = errors.New("invalid purpose")

	// ErrDecode is a decrypted or verified value that doesn't decode as JSON into the type asked for. It carries the
	// decoder's error.
	ErrDecode = errors.New("undecodable value")

	// ErrNegativeLifetime is signing with a ttl below zero, as a deadline that has already passed gives. Nothing is
	// signed: only a ttl of zero signs a token that never expires.
	ErrNegativeLifetime = errors.New("negative token lifetime")
)
