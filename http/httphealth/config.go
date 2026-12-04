package httphealth

import "github.com/sikhlana/pkg/http/httpserver"

// Config is the health server's operator settings: an httpserver Config, squashed so its keys sit directly in the
// section, and validated as httpserver validates a server's.
type Config struct {
	httpserver.Config `mapstructure:",squash"`
}
