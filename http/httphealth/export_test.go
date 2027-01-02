package httphealth

import "time"

// BuiltServer is the name tag the Module provides the health server under, so tests can reach it as ProvideRunner
// does.
const BuiltServer = builtServer

// ConfigTimeout exposes the timeout health-go is handed for c.
func ConfigTimeout(c Check) time.Duration {
	return c.config().Timeout
}
