package httprestclient

import (
	"errors"
	"fmt"
	"net/http"
	"syscall"

	"go.uber.org/fx"
	"resty.dev/v3"

	"github.com/sikhlana/pkg/config/configvalidator"
	"github.com/sikhlana/pkg/http/httpnegotiation"
)

// Provider builds a REST client from a Config around hc, the *http.Client that sends its requests. The Config is
// validated, and an invalid one fails the build, as does a nil hc with ErrNilClient. hc is kept as it is: its
// transport, timeout, redirect policy and cookie jar are the client's own.
//
// Relative request URLs join under the base URL. With a retry count above zero, an idempotent request, or any request
// when non-idempotent retry is allowed, retries on a temporary network error such as a timeout before the response
// headers arrive, a refused or reset connection, a 429 and a 5xx other than 501. It waits by jittered backoff between
// the retry wait and the maximum wait, or on a 429 or 503 for as long as its Retry-After header asks, uncapped. hc's
// timeout bounds each attempt; the request's context bounds the whole request, retries and waits included. resty's
// own logging is discarded.
//
// Request bodies and responses carrying a media type the codecs claim encode and decode through that type's chain,
// application/json included, and each request's Accept and Content-Type follow its result and body, as NewProvider
// describes. Codecs of equal order with overlapping claims fail the build with an error matching
// httpnegotiation.ErrDuplicateMediaType.
type Provider func(cfg Config, hc *http.Client) (*resty.Client, error)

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
	return func(cfg Config, hc *http.Client) (*resty.Client, error) {
		if err := configvalidator.Validate(&cfg); err != nil {
			return nil, fmt.Errorf("validating config: %w", err)
		}

		if hc == nil {
			return nil, ErrNilClient
		}

		negotiator, err := httpnegotiation.NewNegotiator(p.Codecs...)
		if err != nil {
			return nil, fmt.Errorf("building negotiator: %w", err)
		}

		c := resty.NewWithClient(hc).
			SetBaseURL(cfg.BaseURL).
			SetLogger(discard{})

		codecs := negotiator.Codecs()

		register(c, codecs)
		c.AddRequestMiddleware(negotiate(codecs))

		if cfg.RetryCount > 0 {
			c.SetRetryCount(cfg.RetryCount).
				SetRetryWaitTime(cfg.retryWaitTime()).
				SetRetryMaxWaitTime(cfg.retryMaxWaitTime()).
				SetRetryAllowNonIdempotent(cfg.RetryAllowNonIdempotent).
				AddRetryConditions(
					resty.RetryConditionStatusTooManyRequests,
					resty.RetryConditionStatus5XX,
					retryConditionConnection,
				)
		}

		return c, nil
	}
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
