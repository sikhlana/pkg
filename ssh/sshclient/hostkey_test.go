package sshclient_test

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/skeema/knownhosts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	xknownhosts "golang.org/x/crypto/ssh/knownhosts"

	"go.saifmahmud.name/pkg/ssh/sshclient"
)

const (
	certAuthority = "@cert-authority"
	revoked       = "@revoked"
)

// sentinels are the host key failures a caller can tell apart.
var sentinels = []error{
	sshclient.ErrHostKeyUnknown,
	sshclient.ErrHostKeyChanged,
	sshclient.ErrHostKeyRevoked,
	sshclient.ErrNoHostKeyAlgorithm,
}

// requireHostKeyFailure requires that err matches want alone, names the address and came before any authentication.
func requireHostKeyFailure(t *testing.T, s *server, err, want error) {
	t.Helper()

	requireOnly(t, err, want, sentinels)

	require.ErrorContains(t, err, s.addr)

	attempts, _ := s.authentication()
	require.Empty(t, attempts, "no credential was sent")
}

func TestHostKeysThatAreTrusted(t *testing.T) {
	t.Parallel()

	key := newKey(t, ssh.KeyAlgoED25519)
	authority := newKey(t, ssh.KeyAlgoED25519)
	certified := certify(t, key, authority, nil)

	tests := map[string]struct {
		hostKeys []ssh.Signer
		lines    func(addr string) []string
	}{
		"a known host": {
			hostKeys: []ssh.Signer{key},
			lines:    func(addr string) []string { return []string{hostLine(addr, key)} },
		},
		"a hashed name": {
			hostKeys: []ssh.Signer{key},
			lines: func(addr string) []string {
				return []string{xknownhosts.HashHostname(knownhosts.Normalize(addr)) + " " + bare(key)}
			},
		},
		"one of two listed keys of the same type": {
			hostKeys: []ssh.Signer{key},
			lines: func(addr string) []string {
				return []string{hostLine(addr, newKey(t, ssh.KeyAlgoED25519)), hostLine(addr, key)}
			},
		},
		"an authority for the address": {
			hostKeys: []ssh.Signer{certified},
			lines: func(addr string) []string {
				return []string{markedLine(certAuthority, knownhosts.Normalize(addr), authority)}
			},
		},
		"an authority for a pattern, on any port": {
			hostKeys: []ssh.Signer{certified},
			lines:    func(string) []string { return []string{markedLine(certAuthority, "127.*", authority)} },
		},
		"an authority for a server that also has a bare key": {
			hostKeys: []ssh.Signer{key, certified},
			lines:    func(string) []string { return []string{markedLine(certAuthority, "*", authority)} },
		},
		"a listed key, with a certificate from another authority than the listed one": {
			hostKeys: []ssh.Signer{certify(t, key, newKey(t, ssh.KeyAlgoED25519), nil), key},
			lines: func(addr string) []string {
				return []string{markedLine(certAuthority, knownhosts.Normalize(addr), authority), hostLine(addr, key)}
			},
		},
		"a listed key, with an expired certificate": {
			hostKeys: []ssh.Signer{certify(t, key, authority, func(cert *ssh.Certificate) {
				cert.ValidBefore = uint64(time.Now().Add(-time.Hour).Unix())
			}), key},
			lines: func(addr string) []string {
				return []string{markedLine(certAuthority, knownhosts.Normalize(addr), authority), hostLine(addr, key)}
			},
		},
		"a listed key, with a certificate for another name": {
			hostKeys: []ssh.Signer{certify(t, key, authority, func(cert *ssh.Certificate) {
				cert.ValidPrincipals = []string{"elsewhere.test"}
			}), key},
			lines: func(addr string) []string {
				return []string{markedLine(certAuthority, knownhosts.Normalize(addr), authority), hostLine(addr, key)}
			},
		},
		"listed for port 22 on a line that also has a pattern, on any port": {
			hostKeys: []ssh.Signer{key},
			lines:    func(string) []string { return []string{"127.0.0.1,*.staging " + bare(key)} },
		},
		"another key revoked": {
			hostKeys: []ssh.Signer{key},
			lines: func(addr string) []string {
				return []string{hostLine(addr, key), markedLine(revoked, "*", authority)}
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{hostKeys: tt.hostKeys})

			connect(t, s.specKnowing(t, tt.lines(s.addr)...))
		})
	}
}

func TestHostKeysThatAreRefused(t *testing.T) {
	t.Parallel()

	key := newKey(t, ssh.KeyAlgoED25519)
	other := newKey(t, ssh.KeyAlgoED25519)
	authority := newKey(t, ssh.KeyAlgoED25519)
	rsaKey := newKey(t, ssh.KeyAlgoRSA)

	tests := map[string]struct {
		hostKey ssh.Signer
		lines   func(addr string) []string
		want    error
	}{
		"no entry": {
			hostKey: key,
			lines:   func(string) []string { return []string{hostLine("elsewhere.test:22", key)} },
			want:    sshclient.ErrHostKeyUnknown,
		},
		"listed for port 22, beside a pattern for other hosts": {
			hostKey: key,
			lines: func(string) []string {
				return []string{hostLine("127.0.0.1:22", key), "*.elsewhere.test " + bare(other)}
			},
			want: sshclient.ErrHostKeyUnknown,
		},
		"listed for port 22, beside a pattern that matches": {
			hostKey: key,
			lines:   func(string) []string { return []string{hostLine("127.0.0.1:22", key), "* " + bare(other)} },
			want:    sshclient.ErrHostKeyChanged,
		},
		"another key of the same type": {
			hostKey: key,
			lines:   func(addr string) []string { return []string{hostLine(addr, other)} },
			want:    sshclient.ErrHostKeyChanged,
		},
		"another authority's certificate": {
			hostKey: certify(t, key, other, nil),
			lines:   func(string) []string { return []string{markedLine(certAuthority, "*", authority)} },
			want:    sshclient.ErrHostKeyChanged,
		},
		"an authority's key as the server's own": {
			hostKey: authority,
			lines: func(string) []string {
				return []string{markedLine(certAuthority, "*", authority), "* " + bare(key)}
			},
			want: sshclient.ErrHostKeyChanged,
		},
		"a revoked key": {
			hostKey: key,
			lines: func(addr string) []string {
				return []string{hostLine(addr, key), markedLine(revoked, "*", key)}
			},
			want: sshclient.ErrHostKeyRevoked,
		},
		"a revoked key with a certificate": {
			hostKey: certify(t, key, authority, nil),
			lines: func(string) []string {
				return []string{markedLine(certAuthority, "*", authority), markedLine(revoked, "*", key)}
			},
			want: sshclient.ErrHostKeyRevoked,
		},
		"a revoked authority": {
			hostKey: certify(t, key, authority, nil),
			lines: func(string) []string {
				return []string{markedLine(certAuthority, "*", authority), markedLine(revoked, "*", authority)}
			},
			want: sshclient.ErrHostKeyRevoked,
		},
		"a listed key, with a certificate from a revoked authority": {
			hostKey: certify(t, key, authority, nil),
			lines: func(string) []string {
				return []string{
					markedLine(certAuthority, "*", authority), "* " + bare(key), markedLine(revoked, "*", authority),
				}
			},
			want: sshclient.ErrHostKeyRevoked,
		},
		"another key of the same type, with another authority's certificate": {
			hostKey: certify(t, key, other, nil),
			lines: func(string) []string {
				return []string{markedLine(certAuthority, "*", authority), "* " + bare(newKey(t, ssh.KeyAlgoED25519))}
			},
			want: sshclient.ErrHostKeyChanged,
		},
		"signing only with SHA-1": {
			hostKey: signsOnlyWith(t, rsaKey, ssh.KeyAlgoRSA),
			lines:   func(addr string) []string { return []string{hostLine(addr, rsaKey)} },
			want:    sshclient.ErrNoHostKeyAlgorithm,
		},
		"a certificate signed with SHA-1": {
			hostKey: certify(t, key, signsOnlyWith(t, rsaKey, ssh.KeyAlgoRSA), nil),
			lines:   func(string) []string { return []string{markedLine(certAuthority, "*", rsaKey)} },
			want:    sshclient.ErrNoHostKeyAlgorithm,
		},
		"a certificate for another host": {
			hostKey: certify(t, key, authority, func(cert *ssh.Certificate) {
				cert.ValidPrincipals = []string{"elsewhere.test"}
			}),
			lines: func(string) []string { return []string{markedLine(certAuthority, "*", authority)} },
		},
		"an expired certificate": {
			hostKey: certify(t, key, authority, func(cert *ssh.Certificate) {
				cert.ValidBefore = uint64(time.Now().Add(-time.Hour).Unix())
			}),
			lines: func(string) []string { return []string{markedLine(certAuthority, "*", authority)} },
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{hostKeys: []ssh.Signer{tt.hostKey}})

			requireHostKeyFailure(t, s, refuse(t, s.specKnowing(t, tt.lines(s.addr)...)), tt.want)
		})
	}
}

func TestAPatternForOtherHostsDoesntChangeWhyAHostIsRefused(t *testing.T) {
	t.Parallel()

	const addr = "db.internal:2222"

	authority, listed := newKey(t, ssh.KeyAlgoED25519), newKey(t, ssh.KeyAlgoED25519)
	line := markedLine(certAuthority, knownhosts.Normalize(addr), authority)

	// presents returns a certificate for the host, as edit changes it.
	presents := func(edit func(cert *ssh.Certificate)) ssh.Signer {
		return certify(t, newKey(t, ssh.KeyAlgoED25519), authority, func(cert *ssh.Certificate) {
			cert.ValidPrincipals = []string{"db.internal"}
			edit(cert)
		})
	}

	for name, tt := range map[string]struct {
		hostKey ssh.Signer
		line    string
		want    string
	}{
		"an expired certificate": {
			hostKey: presents(func(cert *ssh.Certificate) {
				cert.ValidBefore = uint64(time.Now().Add(-time.Hour).Unix())
			}),
			line: line,
			want: "expired",
		},
		"a certificate for another name": {
			hostKey: presents(func(cert *ssh.Certificate) { cert.ValidPrincipals = []string{"elsewhere.test"} }),
			line:    line,
			want:    `principal "db.internal"`,
		},
		"a user's certificate": {
			hostKey: presents(func(cert *ssh.Certificate) { cert.CertType = ssh.UserCert }),
			line:    line,
			want:    "certificate presented as a host key",
		},
		"another key": {
			hostKey: newKey(t, ssh.KeyAlgoED25519),
			line:    hostLine(addr, listed),
			want:    "changed host key",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{hostKeys: []ssh.Signer{tt.hostKey}})
			there := sshclient.WithDialContext(func(ctx context.Context, network, _ string) (net.Conn, error) {
				var d net.Dialer

				return d.DialContext(ctx, network, s.addr)
			})

			var said []string

			for _, lines := range [][]string{{tt.line}, {tt.line, "*.other.test " + bare(listed)}} {
				spec := s.specKnowing(t, lines...)
				spec.Config.Addrs = []string{addr}

				err := refuse(t, spec, there)
				require.ErrorContains(t, err, tt.want)

				// The library's error names the lines for the address alone.
				if mismatch, ok := errors.AsType[*xknownhosts.KeyError](err); ok {
					require.Len(t, mismatch.Want, 1)
					assert.Equal(t, 1, mismatch.Want[0].Line)
				}

				said = append(said, strings.ReplaceAll(err.Error(), spec.Config.KnownHostsFile, "known_hosts"))
			}

			assert.Equal(t, said[0], said[1])
		})
	}
}

func TestAnIPv6AddressOnAnotherPortNeedsALineWithItsPort(t *testing.T) {
	t.Parallel()

	const addr = "[fd00::10]:2222"

	s := startServer(t, serverOptions{})
	key := s.options.hostKeys[0]
	there := sshclient.WithDialContext(func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer

		return d.DialContext(ctx, network, s.addr)
	})

	spec := s.specKnowing(t, hostLine(addr, key))
	spec.Config.Addrs = []string{addr}
	connect(t, spec, there)

	// The library looks for a pattern's line under the address without its brackets, which nothing matches.
	spec = s.specKnowing(t, "* "+bare(key))
	spec.Config.Addrs = []string{addr}
	require.ErrorIs(t, refuse(t, spec, there), sshclient.ErrHostKeyUnknown)
}

func TestAnUnknownHostIsntDialled(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.specKnowing(t, hostLine("elsewhere.test:22", s.options.hostKeys[0]))

	err := refuse(t, spec)

	require.ErrorIs(t, err, sshclient.ErrHostKeyUnknown)
	require.ErrorContains(t, err, spec.Config.KnownHostsFile)

	accepted, _ := s.connections()
	assert.Zero(t, accepted)
}

func TestHostKeyFailuresKeepTheLibrarysError(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	key := s.options.hostKeys[0]

	err := refuse(t, s.specKnowing(t, hostLine("elsewhere.test:22", key)))
	assert.True(t, knownhosts.IsHostUnknown(err))

	other := newKey(t, ssh.KeyAlgoED25519)
	err = refuse(t, s.specKnowing(t, hostLine(s.addr, other)))
	assert.True(t, knownhosts.IsHostKeyChanged(err))
	require.ErrorContains(t, err, ssh.FingerprintSHA256(key.PublicKey()), "the key the server presented")

	err = refuse(t, s.specKnowing(t, hostLine(s.addr, key), markedLine(revoked, "*", key)))

	var library *xknownhosts.RevokedError

	require.ErrorAs(t, err, &library)
	assert.Equal(t, 2, library.Revoked.Line)
}

func TestOneListedTypeIsEnough(t *testing.T) {
	t.Parallel()

	types := []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoRSA}

	var keys []ssh.Signer

	for _, algorithm := range types {
		keys = append(keys, newKey(t, algorithm))
	}

	s := startServer(t, serverOptions{hostKeys: keys})

	for i, algorithm := range types {
		t.Run(algorithm, func(t *testing.T) {
			t.Parallel()

			connect(t, s.specKnowing(t, hostLine(s.addr, keys[i])))
		})
	}
}

func TestAnAuthoritysKeyTypeDoesntMatter(t *testing.T) {
	t.Parallel()

	types := []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoRSA}

	for _, authorityType := range types {
		for _, hostType := range types {
			t.Run(authorityType+" signs "+hostType, func(t *testing.T) {
				t.Parallel()

				authority := newKey(t, authorityType)
				host := certify(t, newKey(t, hostType), authority, nil)
				s := startServer(t, serverOptions{hostKeys: []ssh.Signer{host}})

				connect(t, s.specKnowing(t, markedLine(certAuthority, "*", authority)))
			})
		}
	}
}

func TestAnotherTypeListedBesideAnAuthorityIsntTried(t *testing.T) {
	t.Parallel()

	listed, other := newKey(t, ssh.KeyAlgoED25519), newKey(t, ssh.KeyAlgoED25519)
	key := newKey(t, ssh.KeyAlgoECDSA256)

	s := startServer(t, serverOptions{hostKeys: []ssh.Signer{
		certify(t, newKey(t, ssh.KeyAlgoED25519), other, nil), key,
	}})

	// OpenSSH's own client refuses it too, as a host that has changed.
	err := refuse(t, s.specKnowing(t, markedLine(certAuthority, "*", listed), "* "+bare(key)))

	requireHostKeyFailure(t, s, err, sshclient.ErrHostKeyChanged)
}

func TestNoListedTypeNamesTheTypesOnEachSide(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{hostKeys: []ssh.Signer{newKey(t, ssh.KeyAlgoECDSA256)}})

	err := refuse(t, s.specKnowing(t, hostLine(s.addr, newKey(t, ssh.KeyAlgoED25519))))

	requireHostKeyFailure(t, s, err, sshclient.ErrNoHostKeyAlgorithm)
	require.ErrorContains(t, err, ssh.KeyAlgoED25519)
	require.ErrorContains(t, err, ssh.KeyAlgoECDSA256)
}

func TestOnlyInsecureTypesListedFailsWithoutDialling(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})

	// x/crypto parses a security key's line, and accepts none as a host's key.
	securityKey := base64.StdEncoding.EncodeToString(ssh.Marshal(struct {
		Type        string
		Key         []byte
		Application string
	}{ssh.KeyAlgoSKED25519, make([]byte, 32), "ssh:"}))

	err := refuse(t, s.specKnowing(t, knownhosts.Normalize(s.addr)+" "+ssh.KeyAlgoSKED25519+" "+securityKey))

	requireHostKeyFailure(t, s, err, sshclient.ErrNoHostKeyAlgorithm)
	require.ErrorContains(t, err, ssh.KeyAlgoSKED25519)

	accepted, _ := s.connections()
	assert.Zero(t, accepted, "an empty list would mean x/crypto's defaults")
}

func TestKnownHostsFilesThatCantBeUsed(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.spec(t)

	spec.Config.KnownHostsFile = "/nonexistent/known_hosts"
	err := refuse(t, spec)
	require.ErrorIs(t, err, fs.ErrNotExist)
	require.ErrorContains(t, err, "/nonexistent/known_hosts")

	for name, contents := range map[string]string{
		"no valid line":              "not a line\n",
		"nothing":                    "",
		"a line too long to be read": strings.Repeat("x", 1<<20),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			broken := spec
			broken.Config.KnownHostsFile = writeFile(t, "known_hosts", contents)

			require.ErrorContains(t, refuse(t, broken), broken.Config.KnownHostsFile)
		})
	}

	accepted, _ := s.connections()
	assert.Zero(t, accepted)
}

func TestALineThatDoesntParseIsSkipped(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	key := s.options.hostKeys[0]

	connect(t, s.specKnowing(t, hostLine(s.addr, key), "@revokd * "+bare(key), "nonsense"))
}

// oddConn is a connection whose remote address isn't a host and a port, as a supplied one's may be.
type oddConn struct{ net.Conn }

// RemoteAddr returns an address with no port.
func (oddConn) RemoteAddr() net.Addr {
	return &net.UnixAddr{Name: "@", Net: "unix"}
}

func TestTheKeyIsCheckedByNameWhateverTheRemoteAddress(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	odd := sshclient.WithDialContext(func(ctx context.Context, network, addr string) (net.Conn, error) {
		var d net.Dialer

		conn, err := d.DialContext(ctx, network, addr)

		return oddConn{conn}, err
	})

	connect(t, s.spec(t), odd)

	err := refuse(t, s.specKnowing(t, hostLine(s.addr, newKey(t, ssh.KeyAlgoED25519))), odd)
	require.ErrorIs(t, err, sshclient.ErrHostKeyChanged)
}

// bare returns key's type and base64 text, as a known hosts line ends.
func bare(key ssh.Signer) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey())))
}
