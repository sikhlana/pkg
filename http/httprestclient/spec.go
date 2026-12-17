package httprestclient

import (
	"cmp"
	"errors"
	"time"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpclient"
)

const (
	// DefaultRetryWaitTime is the least wait between attempts when [Settings.RetryWaitTime] is zero, unless the
	// maximum wait is smaller.
	DefaultRetryWaitTime = 100 * time.Millisecond

	// DefaultRetryMaxWaitTime is the most wait between attempts when [Settings.RetryMaxWaitTime] is zero, unless the
	// retry wait is larger.
	DefaultRetryMaxWaitTime = 2 * time.Second
)

// Spec is what a REST client is built from: the operator's [Config] beside the developer's [Settings], each embedding
// its httpclient counterpart. A [ProvideClient] constructor returns one, and the [Provider] takes one.
type Spec struct {
	// Config is the client's operator config, as configloader loads it.
	Config Config

	Settings
}

// Settings is a REST client's developer settings: its httpclient client's, embedded, and its retry policy, which code
// relies on, since whether a call is safe to retry is the code's to say. Each zero means its default, and a zero
// RetryCount turns retry off. The [Provider] checks them, reporting each problem under its field path, such as
// Settings.RetryCount or Settings.Timeout.
type Settings struct {
	// Settings is the httpclient client's settings: its timeouts, pool limits and reload interval. Its Timeout bounds
	// each attempt on its own. The squash puts its problems under their promoted path, Settings.Timeout.
	httpclient.Settings `mapstructure:",squash"`

	// RetryCount is how many times a failed request is retried. Zero turns retry off.
	RetryCount int `validate:"gte=0"`

	// RetryWaitTime is the least wait between attempts. Zero means [DefaultRetryWaitTime] or RetryMaxWaitTime,
	// whichever is smaller.
	RetryWaitTime time.Duration `validate:"gte=0"`

	// RetryMaxWaitTime is the most wait between attempts, which a Retry-After header can exceed. Zero means
	// [DefaultRetryMaxWaitTime] or the retry wait, whichever is larger.
	RetryMaxWaitTime time.Duration `validate:"omitempty,gte=0,gtefield=RetryWaitTime"`

	// RetryAllowNonIdempotent lets requests with a non-idempotent method, such as POST or PATCH, retry too.
	RetryAllowNonIdempotent bool
}

// validate returns every problem with s together, as one [configvalidator.Errors]: the Config's under their config
// keys, as configloader reports them, the embedded httpclient config's and its TLS section's among them, then the
// Settings' under their field paths, such as Settings.RetryCount and Settings.Timeout.
func (s *Spec) validate() error {
	var errs configvalidator.Errors

	for _, err := range []error{configvalidator.Validate(&s.Config), configvalidator.ValidateField(s, &s.Settings)} {
		if violations, found := errors.AsType[configvalidator.Errors](err); found {
			errs = append(errs, violations...)
		}
	}

	if len(errs) == 0 {
		return nil
	}

	return errs
}

// clientSpec returns the spec of the httpclient client the REST client built from s sends through.
func clientSpec(s Spec) httpclient.Spec {
	return httpclient.Spec{Config: s.Config.Config, Settings: s.Settings.Settings}
}

// retryWaitTime and retryMaxWaitTime never resolve to a wait above the maximum: resty raises any delay below the wait
// to it, so a wait above the maximum would replace the backoff with a fixed wait past what the settings allow.
func (s Settings) retryWaitTime() time.Duration {
	if s.RetryWaitTime == 0 && s.RetryMaxWaitTime > 0 {
		return min(DefaultRetryWaitTime, s.RetryMaxWaitTime)
	}

	return cmp.Or(s.RetryWaitTime, DefaultRetryWaitTime)
}

func (s Settings) retryMaxWaitTime() time.Duration {
	return cmp.Or(s.RetryMaxWaitTime, max(DefaultRetryMaxWaitTime, s.retryWaitTime()))
}
