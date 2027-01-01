package sshclient

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"go.saifmahmud.name/pkg/config/configvalue"
)

// readKey reads cfg's key and passphrase as they are now, returning as soon as ctx ends: a file can block whoever opens
// it, and an encrypted key takes as long to open as whoever made it chose.
func readKey(ctx context.Context, cfg Config) (ssh.Signer, error) {
	parse := func(contents [][]byte) (ssh.Signer, error) { return parseKey(contents[0]) }

	if cfg.Passphrase.IsSet() {
		passphrase, err := await(ctx, func() (*configvalue.Reloader[string], error) {
			return cfg.Passphrase.Open(configvalue.Options[string]{})
		}, nil)
		if err != nil {
			return nil, fmt.Errorf("opening passphrase: %w", err)
		}

		parse = func(contents [][]byte) (ssh.Signer, error) {
			return parseEncryptedKey(contents[0], []byte(passphrase.Get(ctx)))
		}
	}

	key, err := await(ctx, func() (ssh.Signer, error) {
		key, err := configvalue.Open(parse, configvalue.Options[ssh.Signer]{}, cfg.Key)
		if err != nil {
			return nil, err
		}

		return key.Get(ctx), nil
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("opening key: %w", err)
	}

	return key, nil
}

// parseKey parses a key that isn't encrypted. Its errors never carry the parser's, so nothing depends on what that
// quotes.
func parseKey(contents []byte) (ssh.Signer, error) {
	key, err := ssh.ParsePrivateKey(contents)

	if _, encrypted := errors.AsType[*ssh.PassphraseMissingError](err); encrypted {
		return nil, ErrPassphraseRequired
	}

	if err != nil {
		return nil, ErrInvalidKey
	}

	return key, nil
}

// parseEncryptedKey parses a key that passphrase opens. Its errors never carry the parser's, as parseKey's don't.
func parseEncryptedKey(contents, passphrase []byte) (ssh.Signer, error) {
	key, err := ssh.ParsePrivateKeyWithPassphrase(contents, passphrase)
	if err == nil {
		return key, nil
	}

	switch _, plain := parseKey(contents); {
	case plain == nil:
		return nil, ErrPassphraseUnused
	case errors.Is(plain, ErrPassphraseRequired) && isWrong(passphrase, contents, err):
		return nil, ErrWrongPassphrase
	default:
		return nil, ErrInvalidKey
	}
}

// isWrong reports whether passphrase is why an encrypted key failed to parse with err. The parser says so itself, but not
// for an empty passphrase, nor for every older PEM key: those have no check of their own, so now and then a wrong
// passphrase decrypts one to something that isn't a key.
func isWrong(passphrase, contents []byte, err error) bool {
	if len(passphrase) == 0 || errors.Is(err, x509.IncorrectPasswordError) {
		return true
	}

	block, _ := pem.Decode(contents)

	//nolint:staticcheck // ssh-keygen -m PEM still writes such keys.
	der, err := x509.DecryptPEMBlock(block, passphrase)
	if err != nil {
		return false
	}

	// Of the older types, x/crypto takes these two.
	switch block.Type {
	case "RSA PRIVATE KEY":
		_, err = x509.ParsePKCS1PrivateKey(der)
	case "EC PRIVATE KEY":
		_, err = x509.ParseECPrivateKey(der)
	}

	return err != nil
}

// agentKeys is a connection to an SSH agent and the keys the agent signs with over it.
type agentKeys struct {
	conn    net.Conn
	signers []ssh.Signer
}

// openAgent connects to the agent at path and lists its keys. An agent's connection serves one attempt: a request the
// agent never answers holds up every later one on it.
func openAgent(ctx context.Context, path string) (*agentKeys, error) {
	var d net.Dialer

	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("listing the keys of agent %s: %w", path, orEnded(ctx, err))
	}

	signers, err := await(ctx, agent.NewClient(conn).Signers, nil)
	if err != nil {
		_ = conn.Close()

		return nil, fmt.Errorf("listing the keys of agent %s: %w", path, err)
	}

	return &agentKeys{conn: conn, signers: signers}, nil
}

// close closes the agent's connection, which also ends a signature that's waiting on it.
func (a *agentKeys) close() {
	_ = a.conn.Close()
}

// keyOffer offers a connection's keys to its server one at a time, in order. Given to x/crypto together, a key that
// can't sign would end authentication before those after it were offered.
type keyOffer struct {
	signers []ssh.Signer

	// failures are why keys the server would have taken couldn't sign.
	failures []error
}

// addAgents adds an agent's keys after those there are, leaving out one that's there already: a server counts every offer,
// and refuses a client that makes too many.
func (o *keyOffer) addAgents(signers []ssh.Signer) {
	for _, s := range signers {
		key := s.PublicKey().Marshal()

		if slices.ContainsFunc(o.signers, func(there ssh.Signer) bool {
			return bytes.Equal(there.PublicKey().Marshal(), key)
		}) {
			continue
		}

		if as, ok := s.(ssh.AlgorithmSigner); ok {
			s = &watchedSigner{AlgorithmSigner: as, offer: o}
		}

		o.signers = append(o.signers, s)
	}
}

// next is the [ssh.ClientAuthCallback]: it returns the next key as a method of its own, which x/crypto tries whatever it
// tried before. Once there's none left, or the server takes no keys, it returns why keys couldn't sign, or nothing,
// which leaves the error to x/crypto.
func (o *keyOffer) next(auth *ssh.ClientAuthContext) (ssh.AuthMethod, error) {
	if len(o.signers) == 0 || !slices.Contains(auth.AllowedMethods, "publickey") {
		return nil, errors.Join(o.failures...)
	}

	signer := o.signers[0]
	o.signers = o.signers[1:]

	return ssh.PublicKeys(signer), nil
}

// watchedSigner is an agent's key that tells its offer when it can't sign, since x/crypto doesn't tell the callback.
type watchedSigner struct {
	ssh.AlgorithmSigner

	offer *keyOffer
}

// SignWithAlgorithm has the agent sign data.
func (s *watchedSigner) SignWithAlgorithm(rand io.Reader, data []byte, algorithm string) (*ssh.Signature, error) {
	signature, err := s.AlgorithmSigner.SignWithAlgorithm(rand, data, algorithm)
	if err != nil {
		err = fmt.Errorf("signing with the agent's key, %s: %w", describe(s.PublicKey()), err)
		s.offer.failures = append(s.offer.failures, err)
	}

	return signature, err
}
