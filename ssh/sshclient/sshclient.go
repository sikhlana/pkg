// Package sshclient connects to SSH servers, runs commands on them with their arguments quoted, and opens network
// connections through them. A [Provider] takes the operator's [Config] and the developer's [Settings], tries the
// addresses in turn and returns a [Client], a single connection that never reconnects. The server's host key is checked
// against a known hosts file before any credential is sent, connecting is bounded by the caller's context and a timeout
// covering the whole handshake, and keepalives end a connection whose server has stopped answering. The connection is
// opened with golang.org/x/crypto/ssh, and [Client.Goph] gives a goph client over it for SFTP.
package sshclient
