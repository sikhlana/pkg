package tlsconfig

import (
	"errors"

	"go.saifmahmud.name/pkg/config/configvalue"
)

var (
	// ErrIncompleteKeyPair reports an enabled ClientConfig with only one of cert and key set.
	ErrIncompleteKeyPair = errors.New("cert and key must be set together")

	// ErrCAUnused reports a ca beside insecure_skip_verify, which accepts any server certificate and would never use it.
	ErrCAUnused = errors.New("ca is not used with insecure_skip_verify")

	// ErrMissingKeyPair reports an enabled ServerConfig without both cert and key.
	ErrMissingKeyPair = errors.New("cert and key are required when enabled")

	// ErrUnknownClientAuth reports a client_auth other than the ClientAuth constants.
	ErrUnknownClientAuth = errors.New("unknown client_auth")

	// ErrClientCARequired reports a verifying client_auth without a client_ca.
	ErrClientCARequired = errors.New("client_ca is required to verify client certificates")

	// ErrClientCAUnused reports a client_ca beside a client_auth that doesn't verify, which would never read it.
	ErrClientCAUnused = errors.New("client_ca is only used by verify_if_given and require_and_verify")

	// ErrNegativeReloadInterval reports a negative WithReloadInterval, checked when TLSConfig is called whether or not
	// there's anything to open.
	ErrNegativeReloadInterval = configvalue.ErrNegativeInterval

	// ErrNoCertificates reports a CA that holds no PEM certificates.
	ErrNoCertificates = errors.New("no PEM certificates")

	// ErrNoServerName fails a client's handshake with no server name to verify the server's certificate against: with
	// a CA, the client dialled an IP address, or nothing, without ServerName.
	ErrNoServerName = errors.New("no server name to verify the server certificate against: set server_name, " +
		"to the server's IP address when dialling one")

	// ErrNoServerCertificate fails a client's handshake with a server that presented no certificate.
	ErrNoServerCertificate = errors.New("server presented no certificate")

	// ErrCertificateNotCurrent rejects a refreshed key pair whose leaf has expired or isn't valid yet. It's logged, not
	// returned: the last good pair stays.
	ErrCertificateNotCurrent = errors.New("certificate outside its validity period")
)
