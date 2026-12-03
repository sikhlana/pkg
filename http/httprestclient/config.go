package httprestclient

import (
	"cmp"
	"time"

	"github.com/sikhlana/pkg/http/httpclient"
)

const (
	// DefaultRetryWaitTime is the least wait between attempts when RetryWaitTime is zero, unless the maximum wait is
	// smaller.
	DefaultRetryWaitTime = 100 * time.Millisecond

	// DefaultRetryMaxWaitTime is the most wait between attempts when RetryMaxWaitTime is zero, unless the retry wait
	// is larger.
	DefaultRetryMaxWaitTime = 2 * time.Second
)

// Config is a REST client's operator settings, its httpclient client's among them. The httpclient keys sit beside
// the REST keys. Every check is a validate tag, so every problem, the embedded config's TLS section's included, is
// reported at once.
type Config struct {
	httpclient.Config `mapstructure:",squash"`

	// BaseURL is the absolute http or https URL a request's relative URL is joined under. It can't carry a query or a
	// fragment, which the joined path would land in.
	BaseURL string `mapstructure:"base_url" validate:"required,http_url,excludesall=?#"`

	// RetryCount is how many times a failed request is retried. Zero turns retry off.
	RetryCount int `mapstructure:"retry_count" validate:"gte=0"`

	// RetryWaitTime is the least wait between attempts. Zero means DefaultRetryWaitTime or RetryMaxWaitTime, whichever
	// is smaller.
	RetryWaitTime time.Duration `mapstructure:"retry_wait_time" validate:"gte=0"`

	// RetryMaxWaitTime is the most wait between attempts, which a Retry-After header can exceed. Zero means
	// DefaultRetryMaxWaitTime or the retry wait, whichever is larger.
	RetryMaxWaitTime time.Duration `mapstructure:"retry_max_wait_time" validate:"omitempty,gte=0,gtefield=RetryWaitTime"`

	// RetryAllowNonIdempotent lets requests with a non-idempotent method, such as POST or PATCH, retry too.
	RetryAllowNonIdempotent bool `mapstructure:"retry_allow_non_idempotent"`
}

// retryWaitTime and retryMaxWaitTime never resolve to a wait above the maximum: resty raises any delay below the wait to
// it, so a wait above the maximum would replace the backoff with a fixed wait past what the operator allowed.
func (c Config) retryWaitTime() time.Duration {
	if c.RetryWaitTime == 0 && c.RetryMaxWaitTime > 0 {
		return min(DefaultRetryWaitTime, c.RetryMaxWaitTime)
	}

	return cmp.Or(c.RetryWaitTime, DefaultRetryWaitTime)
}

func (c Config) retryMaxWaitTime() time.Duration {
	return cmp.Or(c.RetryMaxWaitTime, max(DefaultRetryMaxWaitTime, c.retryWaitTime()))
}
