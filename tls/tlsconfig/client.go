package tlsconfig

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"time"
)

// TLSConfig returns the TLS configuration for a client to dial with, or nil and no error when the ClientConfig is
// disabled. It runs Validate, then reads the CA and the key pair, returning errors that name the keys read and every
// file path, and never a file's contents or inline PEM. opts are developer wiring, such as WithReloadInterval. The
// key pair and CA refresh as the package doc describes; the key pair is checked only in handshakes where the server
// asks for one.
//
// The key pair is presented through GetClientCertificate only, so Certificates must stay empty. With a CA, the server's
// certificate is verified in VerifyConnection against the current CAs and the connection's server name: wrap
// VerifyConnection rather than replace it, since the VerifyPeerCertificate backstop doesn't check the server name. A
// client dialling an IP address must set ServerName to it, or every handshake fails with ErrNoServerName. Expiry is
// checked against the Time of the configuration returned here, read at each handshake: set Time on this
// configuration, not on a copy. ConnectionState.VerifiedChains stays empty; once the handshake succeeds,
// ConnectionState.PeerCertificates holds the verified server chain.
func (c ClientConfig) TLSConfig(logger *slog.Logger, opts ...Option) (*tls.Config, error) {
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

	cfg := &tls.Config{
		ServerName:         c.ServerName,
		InsecureSkipVerify: c.InsecureSkipVerify, //nolint:gosec // operator opt-in for development, documented as unsafe
	}

	if c.CA.IsSet() && !c.InsecureSkipVerify {
		if err := c.verifyWithCA(cfg, logger, o); err != nil {
			return nil, err
		}
	}

	if !c.Cert.IsSet() {
		return cfg, nil
	}

	pair, err := openKeyPair("tls client key pair", c.Cert, c.Key, logger, o)
	if err != nil {
		return nil, err
	}

	cfg.GetClientCertificate = func(info *tls.CertificateRequestInfo) (*tls.Certificate, error) {
		cert := pair.Get(info.Context())

		// crypto/tls sends no certificate when none in Certificates suits the request, so a server that only asks
		// for one can still complete the handshake. The hook replaces that choice, so it makes it too.
		if supported := info.SupportsCertificate(cert) == nil; !supported {
			return new(tls.Certificate), nil
		}

		return cert, nil
	}

	return cfg, nil
}

// verifyWithCA sets cfg up to verify servers in its hooks, against the current CAs.
func (c ClientConfig) verifyWithCA(cfg *tls.Config, logger *slog.Logger, o options) error {
	cas, err := openPool("tls CAs", "ca", c.CA, logger, o)
	if err != nil {
		return err
	}

	// Native verification can't see rotated CAs, so it's off and the hooks below verify instead. RootCAs keeps the
	// first CAs for a copy that turns it back on.
	cfg.RootCAs = cas.Get(context.Background())
	cfg.InsecureSkipVerify = true

	// crypto/tls leaves ConnectionState.ServerName empty when the name is an IP address, since SNI can't carry one,
	// so server_name stands in. A dialled IP address can't: tls.Dial and http.Transport set it on a copy of the
	// configuration this hook never sees.
	serverName := c.ServerName

	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		name := cs.ServerName

		if name == "" {
			name = serverName
		}

		if name == "" {
			return ErrNoServerName
		}

		return verifyServer(cs.PeerCertificates, cas.Get(context.Background()), name, cfg.Time)
	}

	//nolint:gosec // VerifyConnection, set above, covers resumed sessions; this is the backstop for full ones
	cfg.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
		certs, parseErr := parseCertificates(raw)
		if parseErr != nil {
			return parseErr
		}

		return verifyServer(certs, cas.Get(context.Background()), "", cfg.Time)
	}

	return nil
}

// verifyServer verifies the server's chain against roots and, when name isn't empty, the leaf against name.
func verifyServer(certs []*x509.Certificate, roots *x509.CertPool, name string, now func() time.Time) error {
	if len(certs) == 0 {
		return ErrNoServerCertificate
	}

	if err := verifyChain(certs, roots, name, x509.ExtKeyUsageServerAuth, now); err != nil {
		return fmt.Errorf("verifying server certificate: %w", err)
	}

	return nil
}
