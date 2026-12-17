package httpbroadcast

import (
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

const (
	// DefaultRetryAttempts is how many times a frame is tried on a peer when [PublishSettings.RetryAttempts] is zero.
	DefaultRetryAttempts = 3

	// DefaultRetryMaxDelay caps the wait between attempts on a peer when [PublishSettings.RetryMaxDelay] is zero.
	DefaultRetryMaxDelay = time.Second

	// DefaultBodyLimit is the largest frame the server accepts when [SubscribeSettings.BodyLimit] is zero: 1 MiB.
	DefaultBodyLimit = configsize.MiB
)

// Settings is the http backend's developer settings: how the publish half retries and how large a frame the subscribe
// half accepts, the same in every environment. Each zero means its default. [New] checks them, reporting each problem
// under its field path, such as Settings.Publish.RetryAttempts. The backend's client and server are built at
// httpclient's and httpserver's default settings, which these don't change.
type Settings struct {
	// Publish is the publish half's settings.
	Publish PublishSettings

	// Subscribe is the subscribe half's settings.
	Subscribe SubscribeSettings
}

// PublishSettings is how the publish half retries a peer that certainly didn't receive a frame.
type PublishSettings struct {
	// RetryAttempts is how many times a frame is tried on a peer that certainly didn't receive it. Zero means
	// [DefaultRetryAttempts].
	RetryAttempts int `validate:"gte=0"`

	// RetryMaxDelay caps the jittered, growing wait between attempts. Zero means [DefaultRetryMaxDelay].
	RetryMaxDelay time.Duration `validate:"gte=0"`
}

// SubscribeSettings bounds what the subscribe half's server accepts.
type SubscribeSettings struct {
	// BodyLimit is the largest frame the server accepts. Zero means [DefaultBodyLimit].
	BodyLimit configsize.Bytes `validate:"gte=0"`
}

// WithSettings supplies s as the app's [Settings], which [Module]'s backend is built with.
func WithSettings(s Settings) fx.Option {
	return fxwiring.Settings(wiring, s)
}

// AsSettings annotates v, a [Settings] value for fx.Supply or a constructor returning one first for fx.Provide, to
// provide the app's Settings. It panics on anything else, such as a constructor returning a pointer to Settings.
func AsSettings(v any) any {
	return fxwiring.AsSettings[Settings](wiring, v)
}

// check returns every problem with s's validate tags, each under its field path, such as
// Settings.Publish.RetryAttempts.
func (s Settings) check() error {
	return configvalidator.Validate(&struct{ Settings Settings }{s})
}

// retryAttempts returns RetryAttempts, or DefaultRetryAttempts when it's zero.
func (s PublishSettings) retryAttempts() int {
	if s.RetryAttempts == 0 {
		return DefaultRetryAttempts
	}

	return s.RetryAttempts
}

// retryMaxDelay returns RetryMaxDelay, or DefaultRetryMaxDelay when it's zero.
func (s PublishSettings) retryMaxDelay() time.Duration {
	if s.RetryMaxDelay == 0 {
		return DefaultRetryMaxDelay
	}

	return s.RetryMaxDelay
}

// bodyLimit returns BodyLimit, or [DefaultBodyLimit] when it's zero.
func (s SubscribeSettings) bodyLimit() configsize.Bytes {
	if s.BodyLimit == 0 {
		return DefaultBodyLimit
	}

	return s.BodyLimit
}
