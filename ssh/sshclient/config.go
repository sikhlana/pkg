package sshclient

import (
	"errors"
	"fmt"
	"net"
	"strconv"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
)

// Config is a client's operator settings: where it connects, as whom, and which servers it trusts. Its connect timeout
// and keepalive interval are the developer's, in the [Settings] beside it in a [Spec]. Its fields carry no validate
// tags, so Validate always runs and reports every problem at once, each under its key. The files it names are read for
// each connection, so a rotated one is picked up by the next.
type Config struct {
	// Addrs are the server's host:port addresses, an IPv6 host in brackets, tried in turn until one connects. The host
	// key is looked up under the address as it's written here. Required.
	Addrs []string `mapstructure:"addrs"`

	// User is the user the client authenticates as. Required.
	User string `mapstructure:"user"`

	// Key is the private key the client authenticates with, in PEM. Required unless AgentSocketPath is set.
	Key configvalue.Bytes `mapstructure:"key"`

	// Passphrase opens an encrypted Key.
	Passphrase configvalue.String `mapstructure:"passphrase"`

	// AgentSocketPath is the Unix socket of an SSH agent whose keys are offered after Key. The module never reads
	// SSH_AUTH_SOCK itself.
	AgentSocketPath string `mapstructure:"agent_socket_path"`

	// KnownHostsFile is the path of the OpenSSH known hosts file the server's host key is checked against. Required
	// unless InsecureIgnoreHostKey is on.
	KnownHostsFile string `mapstructure:"known_hosts_file"`

	// InsecureIgnoreHostKey accepts any host key, so whoever answers at the address gets the connection. For development
	// only: each connection logs a warning.
	InsecureIgnoreHostKey bool `mapstructure:"insecure_ignore_host_key"`
}

// Validate returns every problem, joined, each under its key: no addresses, no user or no known hosts file, as the
// required tag reports it; an invalid address with ErrInvalidAddress; ErrNoCredentials; ErrPassphraseWithoutKey; and
// ErrKnownHostsUnused. It reads no files.
func (c Config) Validate() error {
	var errs []error

	required := &configvalidator.RuleError{Tag: "required"}

	if len(c.Addrs) == 0 {
		errs = append(errs, &configvalidator.Error{Key: "addrs", Err: required})
	}

	for i, addr := range c.Addrs {
		if !validAddress(addr) {
			errs = append(errs, &configvalidator.Error{Key: fmt.Sprintf("addrs[%d]", i), Err: ErrInvalidAddress})
		}
	}

	if c.User == "" {
		errs = append(errs, &configvalidator.Error{Key: "user", Err: required})
	}

	if !c.Key.IsSet() && c.AgentSocketPath == "" {
		errs = append(errs, &configvalidator.Error{Key: "key", Err: ErrNoCredentials})
	}

	if c.Passphrase.IsSet() && !c.Key.IsSet() {
		errs = append(errs, &configvalidator.Error{Key: "passphrase", Err: ErrPassphraseWithoutKey})
	}

	switch {
	case c.KnownHostsFile == "" && !c.InsecureIgnoreHostKey:
		errs = append(errs, &configvalidator.Error{Key: "known_hosts_file", Err: required})
	case c.KnownHostsFile != "" && c.InsecureIgnoreHostKey:
		errs = append(errs, &configvalidator.Error{Key: "known_hosts_file", Err: ErrKnownHostsUnused})
	}

	return errors.Join(errs...)
}

// validAddress reports whether addr is a non-empty host and a port from 1 to 65535, as net.SplitHostPort splits it.
func validAddress(addr string) bool {
	host, port, err := net.SplitHostPort(addr)

	if err != nil || host == "" {
		return false
	}

	n, err := strconv.ParseUint(port, 10, 16)

	return err == nil && n > 0
}
