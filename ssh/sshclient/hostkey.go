package sshclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/skeema/knownhosts"
	"golang.org/x/crypto/ssh"
	xknownhosts "golang.org/x/crypto/ssh/knownhosts"
)

// hostKeys is a known hosts file as it reads for one call of a [Provider].
type hostKeys struct {
	path string
	db   *knownhosts.HostKeyDB
}

// hostKeyCheck is how the host key of the server at one address is checked.
type hostKeyCheck struct {
	path string

	// entries are the file's lines for the address, each a host's own key or an authority's.
	entries []knownhosts.PublicKey

	// library is the check of x/crypto, which the module's own goes around.
	library ssh.HostKeyCallback

	// algorithms are those the server may prove a listed key with.
	algorithms []string
}

// readHostKeys reads the known hosts file at path, returning as soon as ctx ends, since a file can block whoever opens it.
func readHostKeys(ctx context.Context, path string) (*hostKeys, error) {
	db, err := await(ctx, func() (*knownhosts.HostKeyDB, error) { return knownhosts.NewDB(path) }, nil)
	if err != nil {
		return nil, fmt.Errorf("reading known hosts file %s: %w", path, err)
	}

	return &hostKeys{path: path, db: db}, nil
}

// checkFor returns the check for the server at addr. It fails with [ErrHostKeyUnknown] when the file has no entry for
// it, since x/crypto would then offer its default algorithms, SHA-1 among them, and the library would take a key listed
// for port 22 on any other. It fails with [ErrNoHostKeyAlgorithm] when no secure algorithm proves a listed key.
func (h *hostKeys) checkFor(addr string) (*hostKeyCheck, error) {
	c := &hostKeyCheck{path: h.path, entries: h.db.HostKeys(addr), library: h.db.HostKeyCallback()}

	if len(c.entries) == 0 {
		return nil, fmt.Errorf("%w: %s has no entry for it: %w", ErrHostKeyUnknown, h.path, &xknownhosts.KeyError{})
	}

	for _, algorithm := range ssh.SupportedAlgorithms().HostKeys {
		if slices.ContainsFunc(c.entries, func(entry knownhosts.PublicKey) bool { return proves(algorithm, entry) }) {
			c.algorithms = append(c.algorithms, algorithm)
		}
	}

	if len(c.algorithms) == 0 {
		return nil, fmt.Errorf("%w: %s lists only %s", ErrNoHostKeyAlgorithm, h.path, c.listed())
	}

	return c, nil
}

// proves reports whether a server can prove itself against entry with algorithm: any certificate's for an authority,
// whose key type says nothing about the types it signs, and those of its own type for a host's key.
func proves(algorithm string, entry knownhosts.PublicKey) bool {
	isCert := strings.Contains(algorithm, "-cert")

	if entry.Cert || isCert {
		return entry.Cert && isCert
	}

	switch algorithm {
	case ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSASHA512:
		return entry.Type() == ssh.KeyAlgoRSA
	default:
		return entry.Type() == algorithm
	}
}

// check is the [ssh.HostKeyCallback]. A certificate that isn't accepted doesn't stop a server whose own key is listed,
// which the certificate holds, as it doesn't with OpenSSH.
func (c *hostKeyCheck) check(addr string, _ net.Addr, key ssh.PublicKey) error {
	cert, ok := key.(*ssh.Certificate)

	if !ok {
		if err := c.checkRevoked(addr, key); err != nil {
			return err
		}

		return c.checkKey(addr, key)
	}

	if err := c.checkRevoked(addr, cert.Key, cert.SignatureKey); err != nil {
		return err
	}

	if err := c.checkCertificate(addr, cert); err != nil && !c.lists(cert.Key, false) {
		return err
	}

	return nil
}

// checkRevoked fails when the file marks one of keys as revoked. x/crypto says so only in text for a certificate's key
// or authority, so it's asked about each key by itself.
func (c *hostKeyCheck) checkRevoked(addr string, keys ...ssh.PublicKey) error {
	for _, key := range keys {
		if revoked, ok := errors.AsType[*xknownhosts.RevokedError](c.ask(addr, key)); ok {
			at := revoked.Revoked

			return fmt.Errorf("%w: %s:%d: %w", ErrHostKeyRevoked, at.Filename, at.Line, revoked)
		}
	}

	return nil
}

// checkKey fails when key isn't one of the address's host keys.
func (c *hostKeyCheck) checkKey(addr string, key ssh.PublicKey) error {
	err := c.ask(addr, key)

	// x/crypto also passes a key listed for port 22 alone, and one listed as an authority's.
	if c.lists(key, false) {
		return err
	}

	changed := fmt.Errorf("%w: %s doesn't list the server's key, %s", ErrHostKeyChanged, c.path, describe(key))

	if mismatch, ok := errors.AsType[*xknownhosts.KeyError](err); ok {
		return fmt.Errorf("%w: %w", changed, mismatch)
	}

	return changed
}

// checkCertificate fails when cert isn't signed, securely, by one of the address's authorities, or isn't valid for it.
func (c *hostKeyCheck) checkCertificate(addr string, cert *ssh.Certificate) error {
	if slices.Contains(ssh.InsecureAlgorithms().HostKeys, cert.Signature.Format) {
		return fmt.Errorf("%w: its certificate is signed with %s", ErrNoHostKeyAlgorithm, cert.Signature.Format)
	}

	if !c.lists(cert.SignatureKey, true) {
		return fmt.Errorf("%w: %s doesn't list the authority of the server's certificate, %s",
			ErrHostKeyChanged, c.path, describe(cert.SignatureKey))
	}

	// The authority is settled, so what's left is whether it's a host's certificate and valid for this one now. The
	// library would say why port 22 failed instead, which it tries after any failure when the file has a pattern.
	checker := ssh.CertChecker{IsHostAuthority: func(ssh.PublicKey, string) bool { return true }}

	return checker.CheckHostKey(addr, nil, cert)
}

// ask returns what x/crypto's check says of key. It gets a zero remote address: the check goes by name, but x/crypto
// parses that address first, and a supplied connection's may not be a host and a port.
func (c *hostKeyCheck) ask(addr string, key ssh.PublicKey) error {
	return c.library(addr, &net.TCPAddr{}, key)
}

// lists reports whether key is one of the address's entries, as an authority or as a host's own key.
func (c *hostKeyCheck) lists(key ssh.PublicKey, authority bool) bool {
	return slices.ContainsFunc(c.entries, func(entry knownhosts.PublicKey) bool {
		return entry.Cert == authority && bytes.Equal(entry.Marshal(), key.Marshal())
	})
}

// listed names the types of key the address's entries have.
func (c *hostKeyCheck) listed() string {
	var types []string

	for _, entry := range c.entries {
		name := entry.Type()

		if entry.Cert {
			name = "certificates"
		}

		if !slices.Contains(types, name) {
			types = append(types, name)
		}
	}

	return strings.Join(types, ", ")
}

// explain returns err, or [ErrNoHostKeyAlgorithm] with the types on each side when err is a handshake that failed for
// having no host key algorithm in common, which ends it before any key is checked. x/crypto wraps the reason once; one
// further inside is about the connection that carries this.
func (c *hostKeyCheck) explain(err error) error {
	negotiation, ok := errors.Unwrap(err).(*ssh.AlgorithmNegotiationError) //nolint:errorlint // See above.

	if !ok || negotiation.What != "host key" {
		return err
	}

	return fmt.Errorf("%w: %s lists %s, and the server has %q",
		ErrNoHostKeyAlgorithm, c.path, c.listed(), negotiation.RequestedAlgorithms)
}

// describe names key in an error, by its type and fingerprint.
func describe(key ssh.PublicKey) string {
	return key.Type() + " " + ssh.FingerprintSHA256(key)
}
