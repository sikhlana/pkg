package crypt

import "time"

// NewWithInterval is newKeyring, for tests that rotate key files without waiting for the default interval.
var NewWithInterval = newKeyring

// SetNow makes k read the time from now, for tests that move the clock without sleeping.
func SetNow(k *Keyring, now func() time.Time) {
	k.now = now
}
