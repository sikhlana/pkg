package tlsconfig

import (
	"log/slog"

	"github.com/sikhlana/pkg/config/configvalue"
)

// label names a piece of TLS material in records: its key with its path, or with "inline" for inline PEM, which is
// never logged.
func label(key string, v configvalue.Value[[]byte]) slog.Attr {
	if path, ok := v.Path(); ok {
		return slog.String(key, path)
	}

	return slog.String(key, "inline")
}
