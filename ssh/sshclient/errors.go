package sshclient

import "errors"

var (
	// ErrInvalidAddress fails validation, under addrs[i], for an address that isn't a non-empty host, an IPv6 one in
	// brackets, followed by a colon and a port from 1 to 65535. [Client.DialContext] also returns it, without reaching the
	// server, for a host name with a NUL byte or of more than 255 bytes, over which a server ends the whole connection.
	ErrInvalidAddress = errors.New("invalid address")

	// ErrNoCredentials fails validation, under key, for a config with neither a key nor an agent.
	ErrNoCredentials = errors.New("key or agent_socket_path required")

	// ErrPassphraseWithoutKey fails validation, under passphrase, for a passphrase with no key to open.
	ErrPassphraseWithoutKey = errors.New("passphrase set without a key")

	// ErrKnownHostsUnused fails validation, under known_hosts_file, for a known hosts file that insecure_ignore_host_key
	// would leave unread.
	ErrKnownHostsUnused = errors.New("known hosts file set but insecure_ignore_host_key ignores it")

	// ErrPassphraseRequired fails connecting for an encrypted key with no passphrase.
	ErrPassphraseRequired = errors.New("key is encrypted and needs a passphrase")

	// ErrWrongPassphrase fails connecting for a passphrase that doesn't open the key.
	ErrWrongPassphrase = errors.New("passphrase doesn't open the key")

	// ErrPassphraseUnused fails connecting for a passphrase given with a key that isn't encrypted.
	ErrPassphraseUnused = errors.New("passphrase set but the key isn't encrypted")

	// ErrInvalidKey fails connecting for a key that isn't a PEM private key, or whose type or encryption isn't supported,
	// such as one made with "ssh-keygen -Z aes256-gcm@openssh.com". The error never quotes the key.
	ErrInvalidKey = errors.New("invalid private key: its type or its encryption may not be supported")

	// ErrHostKeyUnknown fails an attempt to connect to an address the known hosts file has no entry for.
	ErrHostKeyUnknown = errors.New("unknown host key")

	// ErrHostKeyChanged fails an attempt to connect to a server whose host key, or whose certificate's authority, isn't
	// among those the known hosts file lists for the address. The server was reinstalled, or something is answering in its
	// place.
	ErrHostKeyChanged = errors.New("changed host key")

	// ErrHostKeyRevoked fails an attempt to connect to a server whose host key, or whose certificate's authority, the
	// known hosts file marks as revoked.
	ErrHostKeyRevoked = errors.New("revoked host key")

	// ErrNoHostKeyAlgorithm fails an attempt to connect to a server that can't prove any of the listed keys with a
	// secure signature algorithm: it has no key of a listed type, it signs only with SHA-1, or an authority signed its
	// certificate with SHA-1.
	ErrNoHostKeyAlgorithm = errors.New("no usable host key algorithm")

	// ErrConnectionLost is what a [Client] ends with when a keepalive goes unanswered, or the network or the server ends
	// the connection. [Client.Wait] returns it, and so does everything using the client then or later. For a client that
	// runs through another, the error also matches why that one ended, which can be [ErrClosed], so check for this one
	// first.
	ErrConnectionLost = errors.New("ssh connection lost")

	// ErrClosed is returned by everything but [Client.Wait] and [Client.Close] once the caller has closed the [Client],
	// unless its context has ended too.
	ErrClosed = errors.New("ssh client closed")

	// ErrNoCommand is returned by [Client.Run] for a command with no arguments, without reaching the server.
	ErrNoCommand = errors.New("no command")

	// ErrInvalidCommand is returned by [Client.Run] for a command that can't be sent, without reaching the server: one
	// with a NUL byte in an argument, or whose quoted line is longer than an SSH message can carry. A server ends the whole
	// connection over either. The error says which it was.
	ErrInvalidCommand = errors.New("invalid command")

	// ErrCommandRefused is returned by [Client.Run] when the server refuses to start the command, or refuses a session to
	// run it in, as one that allows only tunnels does. A server whose sessions are all in use answers the same way.
	ErrCommandRefused = errors.New("command refused by the server")
)
