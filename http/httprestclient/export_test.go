package httprestclient

import "time"

// RetryWaitTime exposes the wait c resolves to.
func RetryWaitTime(c Config) time.Duration {
	return c.retryWaitTime()
}

// RetryMaxWaitTime exposes the maximum wait c resolves to.
func RetryMaxWaitTime(c Config) time.Duration {
	return c.retryMaxWaitTime()
}
