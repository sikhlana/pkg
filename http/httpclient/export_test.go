package httpclient

import "time"

// DialTimeout exposes the dial timeout c resolves to, which the built transport's dialer hides.
func DialTimeout(c Config) time.Duration {
	return c.dialTimeout()
}

// KeepAlive exposes the keep-alive interval c resolves to, which the built transport's dialer hides.
func KeepAlive(c Config) time.Duration {
	return c.keepAlive()
}
