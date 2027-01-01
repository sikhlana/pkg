package socks5dialer

import "time"

// NewRereading is New with a password that's read again once reread has passed since it was last.
func NewRereading(name string, cfg Config, p Params, reread time.Duration) (*Backend, error) {
	return newBackend(name, cfg, p, reread)
}
