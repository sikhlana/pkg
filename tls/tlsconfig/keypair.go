package tlsconfig

import (
	"crypto/tls"
	"fmt"
	"log/slog"
	"time"

	"github.com/sikhlana/pkg/config/configvalue"
)

// openKeyPair opens cert and key as a key pair, named name in records. A refreshed pair is rejected outside its leaf's
// validity period, so a broken renewal can't replace a pair that still works.
func openKeyPair(
	name string,
	cert, key configvalue.Value[[]byte],
	logger *slog.Logger,
	o options,
) (*configvalue.Reloader[*tls.Certificate], error) {
	pair, err := configvalue.Open(parseKeyPair, configvalue.Options[*tls.Certificate]{
		Name:     name,
		Attrs:    []slog.Attr{label("cert", cert), label("key", key)},
		Logger:   logger,
		Interval: o.interval,
		Check:    checkKeyPair,
		Describe: describeKeyPair,
	}, cert, key)
	if err != nil {
		return nil, fmt.Errorf("loading key pair from cert and key: %w", err)
	}

	return pair, nil
}

// parseKeyPair parses a certificate file and its key file, with the parsed leaf in Leaf.
func parseKeyPair(contents [][]byte) (*tls.Certificate, error) {
	pair, err := tls.X509KeyPair(contents[0], contents[1])
	if err != nil {
		return nil, err
	}

	return &pair, nil
}

// describeKeyPair names a key pair by its leaf.
func describeKeyPair(pair *tls.Certificate) []slog.Attr {
	return []slog.Attr{
		slog.String("subject", pair.Leaf.Subject.String()),
		slog.String("serial", pair.Leaf.SerialNumber.String()),
		slog.Time("not_after", pair.Leaf.NotAfter),
	}
}

// checkKeyPair rejects a key pair whose leaf has expired or isn't valid yet.
func checkKeyPair(pair *tls.Certificate) error {
	now := time.Now()

	switch {
	case now.After(pair.Leaf.NotAfter):
		return fmt.Errorf("%w: expired at %s", ErrCertificateNotCurrent, pair.Leaf.NotAfter.Format(time.RFC3339))
	case now.Before(pair.Leaf.NotBefore):
		return fmt.Errorf("%w: not valid until %s", ErrCertificateNotCurrent, pair.Leaf.NotBefore.Format(time.RFC3339))
	default:
		return nil
	}
}
