package llmclient

import (
	"fmt"

	"go.uber.org/fx"
)

// Module collects the providers [ProvideProvider] registers, and fails startup with [ErrDuplicateProvider] for a name
// registered twice, whether or not any client is declared. It doesn't include [httpclient.Module], which the app lists
// itself, since every client's HTTP goes through an http/httpclient client of the same name.
var Module = fx.Module("llmclient",
	fx.Provide(newRegistry),
	fx.Invoke(func(registry) {}),
)

// checkName returns [ErrInvalidName] for an empty name, or one with a character other than an ASCII letter, a digit,
// "-", "_" or ".".
func checkName(name string) error {
	valid := name != ""

	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			valid = false
		}
	}

	if !valid {
		return fmt.Errorf("%w: %q", ErrInvalidName, name)
	}

	return nil
}
