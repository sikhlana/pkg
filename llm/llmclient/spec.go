package llmclient

import (
	"cmp"
	"errors"
	"time"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpclient"
)

// DefaultTimeout bounds each non-streaming call when [Settings.Timeout] is zero. It matches the anthropic SDK's own
// guard on non-streaming calls.
const DefaultTimeout = 10 * time.Minute

// Spec is what a client or an embedder is built from: the operator's [Config] beside the developer's [Settings]. A
// [ProvideClient], [ProvideStreamClient] or [ProvideEmbedder] constructor returns one, [New] and [NewEmbedder] take one
// in [Params], and a [Provider] builds its [Model] from one.
type Spec struct {
	// Config is the client's operator config, as configloader loads it.
	Config Config

	Settings
}

// Settings is a client's developer settings: its call bound, its SDK retries, its output cap and its HTTP client's
// settings, which are the same in every environment. Each zero means its default. The client checks them when it's
// built, reporting each problem under its field path, such as Settings.Timeout or Settings.HTTP.DialTimeout.
type Settings struct {
	// Timeout bounds each non-streaming call, [Client.Complete] and [Embedder.Embed], across the SDK's retries. Zero
	// means [DefaultTimeout]. It never applies to Stream.
	Timeout time.Duration `validate:"gte=0"`

	// MaxRetries sets the SDK's retry count for rate limits and server errors. Nil leaves the SDK's default, and 0
	// turns its retries off.
	MaxRetries *int `validate:"omitempty,gte=0"`

	// MaxOutputTokens caps each answer. Zero leaves the provider's default.
	MaxOutputTokens int `validate:"gte=0"`

	// HTTP is the settings of the http/httpclient client the calls go through, under the client's name: its pool
	// limits, dial and handshake timeouts. Its Timeout must be zero: Timeout bounds calls, and an HTTP timeout would
	// cut every stream.
	HTTP httpclient.Settings
}

// validate returns every problem with s together, as one [configvalidator.Errors]: the Config's under their config
// keys, as configloader reports them, its http section's among them, then the Settings' under their field paths, such
// as Settings.Timeout and Settings.HTTP.DialTimeout.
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

// httpSpec returns the spec of the http/httpclient client the client built from s sends through.
func httpSpec(s Spec) httpclient.Spec {
	return httpclient.Spec{Config: s.Config.HTTP, Settings: s.HTTP}
}

func (s Settings) timeout() time.Duration {
	return cmp.Or(s.Timeout, DefaultTimeout)
}
