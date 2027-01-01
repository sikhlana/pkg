// Package sshdialer is dialer's ssh backend: it connects an app's clients through an SSH server, over one connection that
// all of a dialer's clients share and that the next dial makes again once it's lost.
package sshdialer
