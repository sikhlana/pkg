package tlsconfig

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"time"
)

// TLSConfig returns the TLS configuration for a server to serve with, or nil and no error when the ServerConfig is
// disabled. It runs Validate, then reads the key pair and, for a verifying policy, the client CAs, returning errors
// that name the keys read and every file path, and never a file's contents or inline PEM. opts are developer wiring,
// such as WithReloadInterval. The key pair and client CAs refresh as the package doc describes.
//
// The key pair is served through GetCertificate only, so Certificates must stay empty. For a verifying policy,
// VerifyConnection checks client certificates against the current client CAs: wrap it rather than replace it.
// VerifyPeerCertificate checks them too, as a backstop, so replacing VerifyConnection still rejects a certificate no
// current client CA issued. It checks expiry against the Time of the configuration returned here, read at each
// handshake: set Time on this configuration, not on a copy.
// ClientCAs stays nil and ConnectionState.VerifiedChains stays empty; once the handshake succeeds,
// ConnectionState.PeerCertificates holds the verified client chain.
func (c ServerConfig) TLSConfig(logger *slog.Logger, opts ...Option) (*tls.Config, error) {
	if !c.Enabled {
		return nil, nil //nolint:nilnil // nil is the "no TLS settings" every consumer understands
	}

	if err := c.Validate(); err != nil {
		return nil, err
	}

	o := buildOptions(opts)

	if o.interval < 0 {
		return nil, ErrNegativeReloadInterval
	}

	pair, err := openKeyPair("tls server key pair", c.Cert, c.Key, logger, o)
	if err != nil {
		return nil, err
	}

	cfg := &tls.Config{
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			return pair.Get(hello.Context()), nil
		},
	}

	policy := c.clientAuth()

	switch policy {
	case ClientAuthNone:
		cfg.ClientAuth = tls.NoClientCert
	case ClientAuthRequest, ClientAuthVerifyIfGiven:
		cfg.ClientAuth = tls.RequestClientCert
	case ClientAuthRequire, ClientAuthRequireAndVerify:
		cfg.ClientAuth = tls.RequireAnyClientCert
	}

	if !policy.verifies() {
		return cfg, nil
	}

	cas, err := openPool("tls client CAs", "client_ca", c.ClientCA, logger, o)
	if err != nil {
		return nil, err
	}

	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		return verifyClient(cs.PeerCertificates, cas.Get(context.Background()), cfg.Time)
	}

	//nolint:gosec // VerifyConnection, set above, covers resumed sessions; this is the backstop for full ones
	cfg.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
		certs, parseErr := parseCertificates(raw)
		if parseErr != nil {
			return parseErr
		}

		return verifyClient(certs, cas.Get(context.Background()), cfg.Time)
	}

	return cfg, nil
}

// verifyClient verifies the client's chain, when it presented one, against roots.
func verifyClient(certs []*x509.Certificate, roots *x509.CertPool, now func() time.Time) error {
	if len(certs) == 0 {
		return nil
	}

	if err := verifyChain(certs, roots, "", x509.ExtKeyUsageClientAuth, now); err != nil {
		return fmt.Errorf("verifying client certificate: %w", err)
	}

	return nil
}
