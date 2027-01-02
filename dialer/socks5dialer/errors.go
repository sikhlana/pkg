package socks5dialer

import "errors"

var (
	// ErrInvalidAddress fails validation, under addr, for an address that isn't a non-empty host, an IPv6 one in brackets,
	// followed by a colon and a port from 1 to 65535.
	ErrInvalidAddress = errors.New("invalid address")

	// ErrUserTooLong fails validation, under user, for a user of more than 255 bytes, which is all SOCKS5 has room for.
	ErrUserTooLong = errors.New("user longer than 255 bytes")

	// ErrInvalidPassword fails building a dialer, under password, for one that's empty or of more than 255 bytes, which
	// SOCKS5 doesn't allow, such as a file not yet written. It also rejects what a file rotates to, such as one read
	// mid-write: the last good password is then kept, and a record says so. It never says what the password was, or how
	// long.
	ErrInvalidPassword = errors.New("password empty or longer than 255 bytes")

	// ErrPasswordWithoutUser fails validation, under password, for a password with no user to send it with.
	ErrPasswordWithoutUser = errors.New("password set without a user")
)
