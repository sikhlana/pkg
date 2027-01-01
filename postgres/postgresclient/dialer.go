package postgresclient

import (
	"context"
	"errors"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/dialer"
)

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

// unresolved is pgx's LookupFunc for a pool with a dialer: it returns host as it is, for the dialer's far side to
// resolve. pgx's own resolves it in the process before it dials.
func unresolved(_ context.Context, host string) ([]string, error) {
	return []string{host}, nil
}
