package httprestclient

import "time"

// RetryWaitTime exposes the wait s resolves to.
func RetryWaitTime(s Settings) time.Duration {
	return s.retryWaitTime()
}

// RetryMaxWaitTime exposes the maximum wait s resolves to.
func RetryMaxWaitTime(s Settings) time.Duration {
	return s.retryMaxWaitTime()
}
