package httprestclient

import (
	"errors"
	"fmt"
	"net/http"
	"syscall"

	"resty.dev/v3"

	"github.com/sikhlana/pkg/config/configvalidator"
)

// Provider builds a REST client from a Config around hc, the *http.Client that sends its requests. The Config is
// validated, and an invalid one fails the build, as does a nil hc with ErrNilClient. hc is kept as it is: its
// transport, timeout, redirect policy and cookie jar are the client's own.
//
// Relative request URLs join under the base URL. With a retry count above zero, an idempotent request, or any request
// when non-idempotent retry is allowed, retries on a temporary network error such as a timeout before the response
// headers arrive, a refused or reset connection, a 429 and a 5xx other than 501. It waits by jittered backoff between
// the retry wait and the maximum wait, or on a 429 or 503 for as long as its Retry-After header asks, uncapped. hc's timeout bounds each attempt; the request's context bounds the whole
// request, retries and waits included. resty's own logging is discarded.
type Provider func(cfg Config, hc *http.Client) (*resty.Client, error)

// NewProvider returns the Provider.
func NewProvider() Provider {
	return func(cfg Config, hc *http.Client) (*resty.Client, error) {
		if err := configvalidator.Validate(&cfg); err != nil {
			return nil, fmt.Errorf("validating config: %w", err)
		}

		if hc == nil {
			return nil, ErrNilClient
		}

		c := resty.NewWithClient(hc).
			SetBaseURL(cfg.BaseURL).
			SetLogger(discard{})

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
