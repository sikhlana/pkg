package httpclient

import "time"

// DialTimeout exposes the dial timeout s resolves to, which the built transport's dialer hides.
func DialTimeout(s Settings) time.Duration {
	return s.dialTimeout()
}

// KeepAlive exposes the keep-alive interval s resolves to, which the built transport's dialer hides.
func KeepAlive(s Settings) time.Duration {
	return s.keepAlive()
}
