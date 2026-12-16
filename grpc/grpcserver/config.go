package grpcserver

import (
	"cmp"
	"time"

	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpserver"
)

const (
	// DefaultMaxMessageSize bounds an incoming message when [Config.MaxMessageSize] is zero: 4 MiB, gRPC's own
	// default.
	DefaultMaxMessageSize = 4 * configsize.MiB

	// DefaultMaxCallDuration ends a call when MaxCallDuration is zero and the client's deadline doesn't come first.
	DefaultMaxCallDuration = 5 * time.Minute
)

// Config is a gRPC server's operator settings, its httpserver server's among them. The server's keys sit beside the
// gRPC server's own.
type Config struct {
	httpserver.Config `mapstructure:",squash"`

	// MaxMessageSize bounds an incoming message, a size such as 4MiB or 4194304; a larger one is refused with
	// ResourceExhausted before it reaches the handler. Zero means [DefaultMaxMessageSize].
	MaxMessageSize configsize.Bytes `mapstructure:"max_message_size" validate:"gte=0"`

	// MaxCallDuration ends a call that the client's deadline hasn't ended first, with DeadlineExceeded. It replaces
	// the server's read_timeout and write_timeout for calls, so streams last as long as it allows. Zero means
	// [DefaultMaxCallDuration].
	MaxCallDuration time.Duration `mapstructure:"max_call_duration" validate:"gte=0"`

	// Reflection serves the gRPC server reflection service, listing the served services and describing them, so
	// tools such as grpcurl call the API without its protos. Off by default, since it publishes the API's schema.
	Reflection bool `mapstructure:"reflection"`
}

// Validate returns the server's problems, each under its config key, as [httpserver.Config.Validate] reports them.
// The gRPC server's own keys are checked by their validate tags.
func (c Config) Validate() error {
	return configvalidator.ValidateField(&c, &c.Config)
}

func (c Config) maxMessageSize() configsize.Bytes {
	return cmp.Or(c.MaxMessageSize, DefaultMaxMessageSize)
}

func (c Config) maxCallDuration() time.Duration {
	return cmp.Or(c.MaxCallDuration, DefaultMaxCallDuration)
}
