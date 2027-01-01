package amqpclient

import (
	"context"
	"errors"
	"net"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/dialer"
)

// dialFunc opens a TCP connection to addr.
type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// dialWith returns the dialFunc of a connection that goes through d, or directly when d is nil.
func dialWith(d *dialer.Dialer) dialFunc {
	if d == nil {
		return (&net.Dialer{}).DialContext
	}

	return d.DialContext
}

// checkConfig returns the one of dialers cfg names, or nil when it names none, or every problem with cfg together, each
// under its key, a dialer that can't be had among them.
func checkConfig(cfg *Config, dialers *dialer.Dialers) (*dialer.Dialer, error) {
	err := configvalidator.Validate(cfg)

	if cfg.Dialer == "" {
		return nil, err
	}

	d, dialerErr := dialers.Dialer(cfg.Dialer)
	if dialerErr == nil {
		return d, err
	}

	problems, _ := errors.AsType[configvalidator.Errors](err) // Validate returns nothing else for a Config.

	return nil, append(problems, &configvalidator.Error{Key: "dialer", Err: dialerErr})
}
