package socks5dialer

import (
	"errors"
	"net"
	"strconv"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
)

// maxLength is the longest user, and the longest password, SOCKS5 has room for, in bytes.
const maxLength = 255

// Config is a dialer's socks5 section: the proxy its connections go through, and what the proxy knows the app by. Its
// fields carry no validate tags, so Validate always runs and reports every problem at once, each under its key.
type Config struct {
	// Addr is the proxy's host:port address, an IPv6 host in brackets. Required.
	Addr string `mapstructure:"addr"`

	// User is the user the proxy authenticates. Empty offers the proxy no credentials.
	User string `mapstructure:"user"`

	// Password is User's password, of 1 to 255 bytes. Validate can't see it, so [New] checks that, as it opens it. Unset
	// sends an empty one, for a proxy that goes by the user alone.
	Password configvalue.String `mapstructure:"password"`
}

// Validate returns every problem, joined, each under its key: no address, as the required tag reports it, or an invalid
// one with [ErrInvalidAddress]; [ErrUserTooLong]; and [ErrPasswordWithoutUser]. It reads no files.
func (c Config) Validate() error {
	var errs []error

	switch {
	case c.Addr == "":
		errs = append(errs, &configvalidator.Error{Key: "addr", Err: &configvalidator.RuleError{Tag: "required"}})
	case !validAddress(c.Addr):
		errs = append(errs, &configvalidator.Error{Key: "addr", Err: ErrInvalidAddress})
	}

	if len(c.User) > maxLength {
		errs = append(errs, &configvalidator.Error{Key: "user", Err: ErrUserTooLong})
	}

	if c.Password.IsSet() && c.User == "" {
		errs = append(errs, &configvalidator.Error{Key: "password", Err: ErrPasswordWithoutUser})
	}

	return errors.Join(errs...)
}

// checkPassword returns [ErrInvalidPassword] for a password SOCKS5 doesn't allow.
func checkPassword(password string) error {
	if password == "" || len(password) > maxLength {
		return ErrInvalidPassword
	}

	return nil
}

// validAddress reports whether addr is a non-empty host and a port from 1 to 65535, as net.SplitHostPort splits it.
func validAddress(addr string) bool {
	host, port, err := net.SplitHostPort(addr)

	if err != nil || host == "" {
		return false
	}

	n, err := strconv.ParseUint(port, 10, 16)

	return err == nil && n > 0
}
