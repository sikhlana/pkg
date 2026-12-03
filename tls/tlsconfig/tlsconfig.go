// Package tlsconfig turns operator TLS settings into the *tls.Config a client module dials with or a server module
// serves with: an explicit on switch, the CAs to trust, key pairs and a client certificate policy.
//
// Key pairs and CAs given as files are kept current as they rotate: during a handshake, once the reload interval has
// passed since the last check, the files are re-read and changed contents that parse are swapped in. Inline PEM never
// changes. A refresh that fails, or that brings a key pair whose leaf has expired or isn't valid yet
// (ErrCertificateNotCurrent), keeps the last good value. Loads and swaps log at Info and failures at Warn, through the
// logger TLSConfig is given; a nil logger discards them. Nothing needs starting, and copies made with Clone keep
// refreshing.
package tlsconfig
