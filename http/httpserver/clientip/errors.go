package clientip

import "errors"

// ErrInvalidTrustedProxy is returned by New for a TrustedProxies.Additional entry that is neither an IP address nor a
// CIDR range. The error carries the entry and its index.
var ErrInvalidTrustedProxy = errors.New("invalid trusted proxy")
