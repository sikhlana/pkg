package grpcserver

import (
	"cmp"
	"time"

	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpserver"
)

const (
	// DefaultMaxMessageSize bounds an incoming message when [Settings.MaxMessageSize] is zero: 4 MiB, gRPC's own
	// default.
	DefaultMaxMessageSize = 4 * configsize.MiB

	// DefaultMaxCallDuration ends a call when [Settings.MaxCallDuration] is zero and the client's deadline doesn't come
	// first.
	DefaultMaxCallDuration = 5 * time.Minute
)

// Spec is what a gRPC server is built from: the operator's [Config] beside the developer's [Settings], each embedding
// its httpserver counterpart. A [ProvideServer] constructor returns one, and the [Provider] takes one.
type Spec struct {
	// Config is the server's operator config, as configloader loads it.
	Config Config

	Settings
}

// Settings is a gRPC server's developer settings: its server's, embedded, and its message and call limits, the same in
// every environment. Each zero means its default. The [Provider] checks them, reporting each problem under its field
// path, such as Settings.MaxMessageSize; httpserver's are checked by httpserver's Provider when the server is built.
type Settings struct {
	// Settings is the server's settings: its timeouts, drain delay and TLS reload interval. Its UnencryptedHTTP2 is
	// ignored: [ProvideServer] always turns it on, since gRPC clients speak HTTP/2 with prior knowledge without TLS.
	// The squash puts its problems under their promoted path, Settings.ReadTimeout.
	httpserver.Settings `mapstructure:",squash"`

	// MaxMessageSize bounds an incoming message, such as 4 * configsize.MiB; a larger one is refused with
	// ResourceExhausted before it reaches the handler. Zero means [DefaultMaxMessageSize].
	MaxMessageSize configsize.Bytes `validate:"gte=0"`

	// MaxCallDuration ends a call that the client's deadline hasn't ended first, with DeadlineExceeded. It replaces
	// the server's ReadTimeout and WriteTimeout for calls, so streams last as long as it allows. Zero means
	// [DefaultMaxCallDuration].
	MaxCallDuration time.Duration `validate:"gte=0"`
}

// check returns the problems of s's Settings, each under its field path, such as Settings.MaxMessageSize.
// httpserver's settings are left to httpserver's Provider.
func (s *Spec) check() error {
	return configvalidator.ValidateField(s, &s.Settings)
}

func (s Settings) maxMessageSize() configsize.Bytes {
	return cmp.Or(s.MaxMessageSize, DefaultMaxMessageSize)
}

func (s Settings) maxCallDuration() time.Duration {
	return cmp.Or(s.MaxCallDuration, DefaultMaxCallDuration)
}
