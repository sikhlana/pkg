package crypt

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// EncryptValue returns v encoded as JSON and encrypted with [Keyring.Encrypt] for purpose. It fails with
// [ErrInvalidPurpose] for an empty purpose, and with the encoder's error for a value that can't be encoded.
func (k *Keyring) EncryptValue[T any](ctx context.Context, purpose string, v T) ([]byte, error) {
	if err := checkPurpose(purpose); err != nil {
		return nil, err
	}

	b, err := encode(v)
	if err != nil {
		return nil, err
	}

	return k.Encrypt(ctx, purpose, b)
}

// DecryptValue returns value decrypted with [Keyring.Decrypt] for purpose and decoded from JSON as T, ignoring
// unknown fields and leaving missing ones zero; a JSON null decodes to T's zero value. It fails as Decrypt does, and
// with [ErrDecode] for a plaintext that doesn't decode as T.
func (k *Keyring) DecryptValue[T any](ctx context.Context, purpose string, value []byte) (Opened[T], error) {
	opened, err := k.Decrypt(ctx, purpose, value)
	if err != nil {
		return Opened[T]{}, err
	}

	return decode[T](opened)
}

// SignValue returns v encoded as JSON and signed with [Keyring.Sign] for purpose and ttl. It fails with
// [ErrInvalidPurpose] for an empty purpose, with [ErrNegativeLifetime] for a ttl below zero, and with the encoder's
// error for a value that can't be encoded.
func (k *Keyring) SignValue[T any](ctx context.Context, purpose string, v T, ttl time.Duration) (string, error) {
	if err := checkPurpose(purpose); err != nil {
		return "", err
	}

	if err := checkLifetime(ttl); err != nil {
		return "", err
	}

	b, err := encode(v)
	if err != nil {
		return "", err
	}

	return k.Sign(ctx, purpose, b, ttl)
}

// VerifyValue returns token's payload verified with [Keyring.Verify] for purpose and decoded from JSON as T, ignoring
// unknown fields and leaving missing ones zero; a JSON null decodes to T's zero value. It fails as Verify does, and
// with [ErrDecode] for a payload that doesn't decode as T.
func (k *Keyring) VerifyValue[T any](ctx context.Context, purpose, token string) (Opened[T], error) {
	opened, err := k.Verify(ctx, purpose, token)
	if err != nil {
		return Opened[T]{}, err
	}

	return decode[T](opened)
}

// encode returns v as JSON.
func encode(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encoding value: %w", err)
	}

	return b, nil
}

// decode returns opened with its value decoded from JSON as T.
func decode[T any](opened Opened[[]byte]) (Opened[T], error) {
	var v T

	if err := json.Unmarshal(opened.Value, &v); err != nil {
		return Opened[T]{}, fmt.Errorf("%w: %w", ErrDecode, err)
	}

	return Opened[T]{Value: v, Previous: opened.Previous}, nil
}
