package grpcserver

import (
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// Config is a gRPC server's operator config, its httpserver server's among them: the server's keys sit beside
// reflection. The server's message and call limits, and httpserver's timeouts, are the developer's [Settings].
type Config struct {
	httpserver.Config `mapstructure:",squash"`

	// Reflection serves the gRPC server reflection service, listing the served services and describing them, so
	// tools such as grpcurl call the API without its protos. Off by default, since it publishes the API's schema.
	Reflection bool `mapstructure:"reflection"`
}

// Validate returns the server's problems, each under its config key, as [httpserver.Config.Validate] reports them.
func (c Config) Validate() error {
	return configvalidator.ValidateField(&c, &c.Config)
}
