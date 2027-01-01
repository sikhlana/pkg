package sshclient

// ConnectTimeout and KeepAliveInterval expose the Settings' resolved durations.
var (
	ConnectTimeout    = Settings.connectTimeout
	KeepAliveInterval = Settings.keepAliveInterval
)
