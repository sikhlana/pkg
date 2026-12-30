package httprestclient

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"syscall"

	"go.uber.org/fx"
	"resty.dev/v3"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
)

// Provider builds a REST client from a [Spec] around hc, the *http.Client that sends its requests. The Spec is
// checked, every problem with its Config and its Settings reported together as one configvalidator.Errors, the
// Config's under their config keys and the Settings' under their field paths, such as Settings.RetryCount, the
// embedded httpclient config's and settings' included; an invalid Spec fails the build, as does a nil hc with
// [ErrNilClient]. hc is kept as it is: its transport, timeout, redirect policy and cookie jar are the client's own, so
// the embedded httpclient settings reach the client only through hc, built from them.
//
// Relative request URLs join under the base URL. With a retry count above zero, an idempotent request, or any request
// when non-idempotent retry is allowed, retries on a temporary network error such as a timeout before the response
// headers arrive, a refused or reset connection, a 429 and a 5xx other than 501. It waits by jittered backoff between
// the retry wait and the maximum wait, or on a 429 or 503 for as long as its Retry-After header asks, uncapped. hc's
// timeout bounds each attempt; the request's context bounds the whole request, retries and waits included. Each retry
// starts with an empty error result, so it holds the last answer's fields only. resty's own logging is discarded.
//
// Request bodies and responses carrying a media type the codecs claim encode and decode through that type's chain,
// application/json included, and each request's Accept and Content-Type follow its result and body, as NewProvider
// describes. Codecs of equal order with overlapping claims fail the build with an error matching
// httpnegotiation.ErrDuplicateMediaType.
type Provider func(spec Spec, hc *http.Client) (*resty.Client, error)

// ProviderParams is NewProvider's input.
type ProviderParams struct {
	fx.In

	// Codecs are the codecs every REST client encodes and decodes through: the app's httpnegotiation.CodecGroup under
	// fx, where httpnegotiation.Module plugs in JSON. Without a codec claiming application/json, JSON stays resty's
	// own. A nil codec is left out.
	Codecs []httpnegotiation.Codec `group:"httpnegotiation:codec"`
}

// NewProvider returns a Provider whose clients register, for each exact media type p.Codecs claim, an encoder and a
// decoder walking that type's chain in order, the first codec that can take the value handling it. The
// application/json chain is also registered under resty's json key, so every JSON-like content type, such as
// application/problem+json or application/json; charset=utf-8, decodes through it. Unless the request or the client
// sets one, a request is sent with:
//
//   - Accept: the first claimed media type of each codec that writes and can decode its result, in chain order, each
//     once, with q falling by 0.1 after the first. A request with no result, or one no codec can decode into, carries
//     no Accept, as without codecs;
//   - Content-Type: the written media type of the first codec that can encode its body. A string, []byte or
//     io.Reader body, or one no codec can encode, gets the type resty detects, as without codecs.
func NewProvider(p ProviderParams) Provider {
	return func(spec Spec, hc *http.Client) (*resty.Client, error) {
		if err := spec.validate(); err != nil {
			return nil, fmt.Errorf("validating spec: %w", err)
		}

		if hc == nil {
			return nil, ErrNilClient
		}

		negotiator, err := httpnegotiation.NewNegotiator(p.Codecs...)
		if err != nil {
			return nil, fmt.Errorf("building negotiator: %w", err)
		}

		c := resty.NewWithClient(hc).
			SetBaseURL(spec.Config.BaseURL).
			SetLogger(discard{})

		codecs := negotiator.Codecs()

		register(c, codecs)
		c.AddRequestMiddleware(negotiate(codecs)).
			AddRequestMiddleware(clearResultError)

		if s := spec.Settings; s.RetryCount > 0 {
			c.SetRetryCount(s.RetryCount).
				SetRetryWaitTime(s.retryWaitTime()).
				SetRetryMaxWaitTime(s.retryMaxWaitTime()).
				SetRetryAllowNonIdempotent(s.RetryAllowNonIdempotent).
				AddRetryConditions(
					resty.RetryConditionStatusTooManyRequests,
					resty.RetryConditionStatus5XX,
					retryConditionConnection,
				)
		}

		return c, nil
	}
}

// clearResultError is a request middleware that empties r's error result before each retry. resty decodes every failed
// attempt into the same value, so a field a later answer leaves out would keep the earlier one's, and after a success
// the caller's value would still hold the failure. A retry hook could do it too, but a request that sets its own hooks
// skips the client's, and a request whose context ends during the wait would lose the answer it did get.
func clearResultError(_ *resty.Client, r *resty.Request) error {
	if v := reflect.Indirect(reflect.ValueOf(r.ResultError)); r.Attempt > 1 && v.CanSet() {
		v.SetZero()
	}

	return nil
}

// retryConditionConnection retries a refused or reset connection, which resty's default condition doesn't: it retries
// only errors that report themselves temporary, and syscall.Errno does that for neither.
func retryConditionConnection(_ *resty.Response, err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET)
}

// discard is a resty logger that writes nothing.
type discard struct{}

func (discard) Errorf(string, ...any) {}

func (discard) Warnf(string, ...any) {}

func (discard) Debugf(string, ...any) {}
