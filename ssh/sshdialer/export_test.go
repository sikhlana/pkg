package sshdialer

import "net"

// Wrap exposes what a dial returns for inner, sshclient's connection to addr.
func Wrap(inner net.Conn, network, addr string) net.Conn {
	return newConn(inner, network, addr)
}
