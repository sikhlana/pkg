package tlsconfig

import (
	"errors"

	"go.saifmahmud.name/pkg/config/configvalue"
)

// ClientAuth is a server's policy for client certificates.
type ClientAuth string

const (
	// ClientAuthNone doesn't ask clients for a certificate.
	ClientAuthNone ClientAuth = "none"

	// ClientAuthRequest asks for a certificate, but neither requires nor verifies one.
	ClientAuthRequest ClientAuth = "request"

	// ClientAuthRequire requires a certificate, but doesn't verify it.
	ClientAuthRequire ClientAuth = "require"

	// ClientAuthVerifyIfGiven asks for a certificate, and verifies it against the client CAs when one is presented.
	ClientAuthVerifyIfGiven ClientAuth = "verify_if_given"

	// ClientAuthRequireAndVerify requires a certificate, and verifies it against the client CAs.
	ClientAuthRequireAndVerify ClientAuth = "require_and_verify"
)

// ClientConfig is a client's operator TLS settings, for a client module to embed in its own Config. Every field but
// Enabled is ignored while Enabled is false, so an operator can switch TLS off without removing the settings.
//
// The CA and the key pair each take inline PEM or a file: URI. A file is re-read as it rotates; inline PEM never
// changes.
type ClientConfig struct {
	// Enabled turns TLS on. When false, TLSConfig returns nil.
	Enabled bool `mapstructure:"enabled"`

	// CA holds PEM certificates that replace the system roots for verifying the server.
	CA configvalue.Bytes `mapstructure:"ca"`

	// ServerName is the name the server's certificate is verified against, and sent as SNI, in place of the dialled
	// host.
	ServerName string `mapstructure:"server_name"`

	// InsecureSkipVerify accepts any server certificate. For development only.
	InsecureSkipVerify bool `mapstructure:"insecure_skip_verify"`

	// Cert is a PEM certificate the client presents to servers that ask for one. Set with Key.
	Cert configvalue.Bytes `mapstructure:"cert"`

	// Key is the PEM private key for Cert. Set with Cert.
	Key configvalue.Bytes `mapstructure:"key"`
}

// Validate returns every problem with an enabled ClientConfig, joined: ErrIncompleteKeyPair for only one of Cert and
// Key set, and ErrCAUnused for CA set beside InsecureSkipVerify, which would never use it. A disabled ClientConfig is
// always valid. It reads no files.
func (c ClientConfig) Validate() error {
	if !c.Enabled {
		return nil
	}

	var errs []error

	if c.Cert.IsSet() != c.Key.IsSet() {
		errs = append(errs, ErrIncompleteKeyPair)
	}

	if c.CA.IsSet() && c.InsecureSkipVerify {
		errs = append(errs, ErrCAUnused)
	}

	return errors.Join(errs...)
}

// ServerConfig is a server's operator TLS settings, for a server module to embed in its own Config. Every field but
// Enabled is ignored while Enabled is false, so an operator can switch TLS off without removing the settings.
//
// The key pair and the client CA each take inline PEM or a file: URI. A file is re-read as it rotates; inline PEM never
// changes.
type ServerConfig struct {
	// Enabled turns TLS on. When false, TLSConfig returns nil.
	Enabled bool `mapstructure:"enabled"`

	// Cert is the server's PEM certificate, with any intermediates after it.
	Cert configvalue.Bytes `mapstructure:"cert"`

	// Key is the PEM private key for the certificate.
	Key configvalue.Bytes `mapstructure:"key"`

	// ClientCA holds PEM certificates of the CAs that client certificates must chain to.
	ClientCA configvalue.Bytes `mapstructure:"client_ca"`

	// ClientAuth is the client certificate policy. Unset means ClientAuthRequireAndVerify when a client CA is set,
	// and ClientAuthNone otherwise.
	ClientAuth ClientAuth `mapstructure:"client_auth"`
}

// Validate returns every problem with an enabled ServerConfig, joined: ErrMissingKeyPair, ErrUnknownClientAuth,
// ErrClientCARequired and ErrClientCAUnused. A disabled ServerConfig is always valid. It reads no files.
func (c ServerConfig) Validate() error {
	if !c.Enabled {
		return nil
	}

	var errs []error

	if !c.Cert.IsSet() || !c.Key.IsSet() {
		errs = append(errs, ErrMissingKeyPair)
	}

	switch c.clientAuth() {
	case ClientAuthNone, ClientAuthRequest, ClientAuthRequire:
		if c.ClientCA.IsSet() {
			errs = append(errs, ErrClientCAUnused)
		}
	case ClientAuthVerifyIfGiven, ClientAuthRequireAndVerify:
		if !c.ClientCA.IsSet() {
			errs = append(errs, ErrClientCARequired)
		}
	default:
		errs = append(errs, ErrUnknownClientAuth)
	}

	return errors.Join(errs...)
}

// clientAuth returns ClientAuth, or the policy an unset one means.
func (c ServerConfig) clientAuth() ClientAuth {
	switch {
	case c.ClientAuth != "":
		return c.ClientAuth
	case c.ClientCA.IsSet():
		return ClientAuthRequireAndVerify
	default:
		return ClientAuthNone
	}
}

// verifies reports whether the policy verifies client certificates.
func (a ClientAuth) verifies() bool {
	return a == ClientAuthVerifyIfGiven || a == ClientAuthRequireAndVerify
}
