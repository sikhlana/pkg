package tlsconfig

import (
	"crypto/x509"
	"fmt"
	"log/slog"

	"github.com/sikhlana/pkg/config/configvalue"
)

// openPool opens ca, set under key, as a pool of CAs, named name in records.
func openPool(
	name, key string,
	ca configvalue.Value[[]byte],
	logger *slog.Logger,
	o options,
) (*configvalue.Reloader[*x509.CertPool], error) {
	pool, err := configvalue.Open(parsePool, configvalue.Options[*x509.CertPool]{
		Name:     name,
		Attrs:    []slog.Attr{label(key, ca)},
		Logger:   logger,
		Interval: o.interval,
	}, ca)
	if err != nil {
		return nil, fmt.Errorf("loading %s: %w", key, err)
	}

	return pool, nil
}

// parsePool parses a file of PEM certificates into a pool, failing with ErrNoCertificates when it holds none.
func parsePool(contents [][]byte) (*x509.CertPool, error) {
	pool := x509.NewCertPool()

	if !pool.AppendCertsFromPEM(contents[0]) {
		return nil, ErrNoCertificates
	}

	return pool, nil
}
