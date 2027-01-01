package sshclient_test

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"io/fs"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// fileValue returns a value read from the file at path, as an operator gives one.
func fileValue[T any](t *testing.T, path string) configvalue.Value[T] {
	t.Helper()

	var v configvalue.Value[T]

	require.NoError(t, v.UnmarshalText([]byte("file://"+path)))

	return v
}

func TestTheKeyIsOfferedFirstThenTheAgents(t *testing.T) {
	t.Parallel()

	key := newPrivateKey(t, ssh.KeyAlgoED25519)
	first := newPrivateKey(t, ssh.KeyAlgoECDSA256)
	second := newPrivateKey(t, ssh.KeyAlgoRSA)

	s := startServer(t, serverOptions{users: []ssh.PublicKey{signer(t, second).PublicKey()}})
	spec := s.spec(t)
	spec.Config.Key = configvalue.Literal(encode(t, key, ""))
	spec.Config.AgentSocketPath = startAgent(t, agentOptions{}, first, second)

	connect(t, spec)

	_, offered := s.authentication()
	assert.Equal(t, []string{
		ssh.FingerprintSHA256(signer(t, key).PublicKey()),
		ssh.FingerprintSHA256(signer(t, first).PublicKey()),
		ssh.FingerprintSHA256(signer(t, second).PublicKey()),
	}, offered)
}

func TestAKeyThatsAlsoInTheAgentIsOfferedOnce(t *testing.T) {
	t.Parallel()

	key, other := newPrivateKey(t, ssh.KeyAlgoED25519), newPrivateKey(t, ssh.KeyAlgoED25519)

	// A server may look a key up once however often it's offered, so this counts attempts, which are what it limits.
	attempts := func(agentKeys ...crypto.PrivateKey) []string {
		s := startServer(t, serverOptions{users: []ssh.PublicKey{signer(t, other).PublicKey()}})
		spec := s.spec(t)
		spec.Config.Key = configvalue.Literal(encode(t, key, ""))
		spec.Config.AgentSocketPath = startAgent(t, agentOptions{}, agentKeys...)

		connect(t, spec)

		made, _ := s.authentication()

		return made
	}

	assert.Equal(t, attempts(other), attempts(key, other))
}

func TestAnAgentAlone(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.Config.Key = configvalue.Bytes{}
	spec.Config.AgentSocketPath = startAgent(t, agentOptions{}, s.user)

	connect(t, spec)
}

func TestAnAgentsKeyThatCantSignDoesntStopTheNext(t *testing.T) {
	t.Parallel()

	key := newPrivateKey(t, ssh.KeyAlgoED25519)
	unplugged, declined := newPrivateKey(t, ssh.KeyAlgoED25519), newPrivateKey(t, ssh.KeyAlgoED25519)
	working := newPrivateKey(t, ssh.KeyAlgoED25519)

	var accepted []ssh.PublicKey

	for _, k := range []crypto.PrivateKey{unplugged, declined, working} {
		accepted = append(accepted, signer(t, k).PublicKey())
	}

	s := startServer(t, serverOptions{users: accepted})
	spec := s.spec(t)
	spec.Config.Key = configvalue.Literal(encode(t, key, ""))
	spec.Config.AgentSocketPath = startAgent(t,
		agentOptions{broken: []crypto.PrivateKey{unplugged, declined}}, working)

	connect(t, spec)

	_, offered := s.authentication()
	assert.Equal(t, []string{
		ssh.FingerprintSHA256(signer(t, key).PublicKey()),
		ssh.FingerprintSHA256(accepted[0]),
		ssh.FingerprintSHA256(accepted[1]),
		ssh.FingerprintSHA256(accepted[2]),
	}, offered, "the configured key first, then the agent's in its order")
}

func TestWhyAnAgentsKeyCouldntSignIsKept(t *testing.T) {
	t.Parallel()

	unplugged := newPrivateKey(t, ssh.KeyAlgoED25519)

	s := startServer(t, serverOptions{users: []ssh.PublicKey{signer(t, unplugged).PublicKey()}})
	spec := s.spec(t)
	spec.Config.AgentSocketPath = startAgent(t,
		agentOptions{broken: []crypto.PrivateKey{unplugged}}, newPrivateKey(t, ssh.KeyAlgoED25519))

	// The key after it is refused, which would otherwise be all the error said.
	err := refuse(t, spec)

	require.ErrorContains(t, err, "failed to sign")
	require.ErrorContains(t, err, ssh.FingerprintSHA256(signer(t, unplugged).PublicKey()))
}

func TestAServerThatTakesNoKeysIsOfferedNone(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{passwordsOnly: true})

	require.ErrorContains(t, refuse(t, s.spec(t)), "unable to authenticate")

	attempts, _ := s.authentication()
	assert.Equal(t, []string{"none"}, attempts)
}

func TestTheAgentsConnectionLastsOnlyAsLongAsConnecting(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.Config.AgentSocketPath = startAgent(t, agentOptions{}, newPrivateKey(t, ssh.KeyAlgoED25519))

	var client *sshclient.Client

	succeeded := track(t, func() { client = connect(t, spec) })

	// The agent client's reader ends when its connection is closed.
	require.Eventually(t, func() bool {
		_, stacks := succeeded.left()

		return stacks != "" && !strings.Contains(stacks, "ssh/agent")
	}, eventually, poll)

	require.NoError(t, client.Close())

	spec.Config.Key = configvalue.Literal(encode(t, newPrivateKey(t, ssh.KeyAlgoED25519), ""))
	track(t, func() { refuse(t, spec) }).requireNone(t)
}

func TestAnAgentThatCantBeUsedFailsTheCall(t *testing.T) {
	t.Parallel()

	stalled := startAgent(
		t,
		agentOptions{stall: func(_ int, op string) bool { return op == "list" }},
		newPrivateKey(t, ssh.KeyAlgoED25519),
	)

	for name, tt := range map[string]struct {
		path string
		want error
	}{
		"nothing listens":    {path: "/nonexistent/agent.sock", want: fs.ErrNotExist},
		"it never lists its": {path: stalled, want: context.DeadlineExceeded},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := startServer(t, serverOptions{})
			spec := s.spec(t)
			spec.Config.Addrs = []string{s.addr, s.addr}
			spec.Config.KnownHostsFile = knownHosts(t, hostLine(s.addr, s.options.hostKeys[0]))
			spec.Config.AgentSocketPath = tt.path

			if tt.path == stalled {
				spec.ConnectTimeout = 200 * time.Millisecond
			}

			var err error

			left := track(t, func() { err = refuse(t, spec) })

			require.ErrorIs(t, err, tt.want)
			require.ErrorContains(t, err, tt.path)
			assert.Equal(t, 1, strings.Count(err.Error(), "keys of agent"), "the second address isn't tried")
			left.requireNone(t)

			accepted, _ := s.connections()
			assert.Zero(t, accepted, "no server is dialled")
		})
	}
}

func TestKeysThatCantBeUsed(t *testing.T) {
	t.Parallel()

	const passphrase = "correct horse battery staple"

	key := newPrivateKey(t, ssh.KeyAlgoED25519)
	plain := string(encode(t, key, ""))
	encrypted := string(encode(t, key, passphrase))

	// ssh-keygen -Z writes keys with ciphers x/crypto doesn't know. The two names are as long as each other.
	block, _ := pem.Decode([]byte(encrypted))
	require.Contains(t, string(block.Bytes), "aes256-ctr")
	block.Bytes = bytes.Replace(block.Bytes, []byte("aes256-ctr"), []byte("aes128-ctr"), 1)
	unknownCipher := string(pem.EncodeToMemory(block))

	small, err := ecdsa.GenerateKey(elliptic.P224(), rand.Reader)
	require.NoError(t, err)

	der, err := x509.MarshalECPrivateKey(small)
	require.NoError(t, err)

	tests := map[string]struct {
		key        string
		passphrase string
		want       error
	}{
		"encrypted, with no passphrase": {key: encrypted, want: sshclient.ErrPassphraseRequired},
		"encrypted, with the wrong one": {
			key:        encrypted,
			passphrase: "hunter2",
			want:       sshclient.ErrWrongPassphrase,
		},
		"not encrypted, with one":          {key: plain, passphrase: passphrase, want: sshclient.ErrPassphraseUnused},
		"not a key":                        {key: "s3cret", want: sshclient.ErrInvalidKey},
		"not a key, with a passphrase":     {key: "s3cret", passphrase: passphrase, want: sshclient.ErrInvalidKey},
		"a key of a type SSH doesn't know": {key: unknownKey, want: sshclient.ErrInvalidKey},
		"a key cut short":                  {key: truncated(plain), want: sshclient.ErrInvalidKey},
		"an encrypted key cut short":       {key: truncated(encrypted), want: sshclient.ErrInvalidKey},
		"encrypted in a way SSH doesn't know, with its passphrase": {
			key:        unknownCipher,
			passphrase: passphrase,
			want:       sshclient.ErrInvalidKey,
		},
		"an older key of a type SSH no longer takes, with its passphrase": {
			key:        encodeOlder(t, "DSA PRIVATE KEY", []byte("a DSA key"), passphrase),
			passphrase: passphrase,
			want:       sshclient.ErrInvalidKey,
		},
		"an older key on a curve SSH doesn't use, with its passphrase": {
			key:        encodeOlder(t, "EC PRIVATE KEY", der, passphrase),
			passphrase: passphrase,
			want:       sshclient.ErrInvalidKey,
		},
		"a public key instead of a private": {key: hostLine("a:22", signer(t, key)), want: sshclient.ErrInvalidKey},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var records logs

			s := startServer(t, serverOptions{})
			spec := s.spec(t)

			if tt.passphrase != "" {
				spec.Config.Passphrase = configvalue.Literal(tt.passphrase)
			}

			provider := sshclient.NewProvider(sshclient.ProviderParams{Logger: records.logger()})

			for _, value := range []configvalue.Bytes{
				configvalue.Literal([]byte(tt.key)),
				fileValue[[]byte](t, writeFile(t, "key", tt.key)),
			} {
				spec.Config.Key = value
				_, failure := provider(t.Context(), spec)

				requireOnly(t, failure, tt.want, []error{
					sshclient.ErrPassphraseRequired,
					sshclient.ErrWrongPassphrase,
					sshclient.ErrPassphraseUnused,
					sshclient.ErrInvalidKey,
				})

				if path, ok := value.Path(); ok {
					require.ErrorContains(t, failure, path)
				}

				assertNoSecret(t, failure.Error(), tt.key, tt.passphrase)
				assertNoSecret(t, records.String(), tt.key, tt.passphrase)
			}

			accepted, _ := s.connections()
			assert.Zero(t, accepted, "nothing is dialled")
		})
	}
}

func TestAPassphraseThatDoesntOpenTheKeyIsntTheKeysFault(t *testing.T) {
	t.Parallel()

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.Config.Key = configvalue.Literal(encode(t, s.user, "correct horse battery staple"))

	for name, passphrase := range map[string]configvalue.String{
		"an empty one":          configvalue.Literal(""),
		"an empty file":         fileValue[string](t, writeFile(t, "passphrase", "")),
		"a file with a newline": fileValue[string](t, writeFile(t, "passphrase", "\n")),
		"another one":           configvalue.Literal("hunter2"),
	} {
		spec.Config.Passphrase = passphrase

		require.ErrorIs(t, refuse(t, spec), sshclient.ErrWrongPassphrase, name)
	}

	// The older PEM encryption has no check of its own, so now and then a wrong passphrase leaves something that fails
	// to parse in some other way.
	der, err := x509.MarshalECPrivateKey(ecdsaKey(t))
	require.NoError(t, err)

	spec.Config.Key = configvalue.Literal([]byte(encodeOlder(t, "EC PRIVATE KEY", der, "right")))

	for i := range 4000 {
		spec.Config.Passphrase = configvalue.Literal(strconv.Itoa(i))

		require.ErrorIs(t, refuse(t, spec), sshclient.ErrWrongPassphrase, i)
	}
}

// encodeOlder returns der as a PEM file of the older kind, encrypted with passphrase.
func encodeOlder(t *testing.T, kind string, der []byte, passphrase string) string {
	t.Helper()

	//nolint:staticcheck // ssh-keygen -m PEM still writes such keys, and there's no other way to make one.
	block, err := x509.EncryptPEMBlock(rand.Reader, kind, der, []byte(passphrase), x509.PEMCipherAES128)
	require.NoError(t, err)

	return string(pem.EncodeToMemory(block))
}

// ecdsaKey returns a new ECDSA private key.
func ecdsaKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()

	key, ok := newPrivateKey(t, ssh.KeyAlgoECDSA256).(*ecdsa.PrivateKey)
	require.True(t, ok)

	return key
}

func TestAnEncryptedKeyWithItsPassphrase(t *testing.T) {
	t.Parallel()

	const passphrase = "correct horse battery staple"

	s := startServer(t, serverOptions{})
	spec := s.spec(t)
	spec.Config.Key = fileValue[[]byte](t, writeFile(t, "key", string(encode(t, s.user, passphrase))))

	spec.Config.Passphrase = configvalue.Literal(passphrase)
	connect(t, spec)

	spec.Config.Passphrase = fileValue[string](t, writeFile(t, "passphrase", passphrase+"\n"))
	connect(t, spec)

	spec.Config.Passphrase = fileValue[string](t, "/nonexistent/passphrase")
	err := refuse(t, spec)
	require.ErrorIs(t, err, fs.ErrNotExist)
	require.ErrorContains(t, err, "/nonexistent/passphrase")
}

func TestRefusedCredentialsStayOutOfTheErrorAndTheRecords(t *testing.T) {
	t.Parallel()

	const passphrase = "correct horse battery staple"

	var records logs

	s := startServer(t, serverOptions{})
	key := string(encode(t, newPrivateKey(t, ssh.KeyAlgoED25519), passphrase))
	spec := s.spec(t)
	spec.Config.Key = configvalue.Literal([]byte(key))
	spec.Config.Passphrase = configvalue.Literal(passphrase)

	_, err := sshclient.NewProvider(sshclient.ProviderParams{Logger: records.logger()})(t.Context(), spec)

	require.ErrorContains(t, err, s.addr)
	assertNoSecret(t, err.Error(), key, passphrase)
	assertNoSecret(t, records.String(), key, passphrase)
}

// unknownKey is a PEM block of a type that isn't a private key SSH uses.
var unknownKey = "-----BEGIN DSA PARAMETERS-----\n" +
	base64.StdEncoding.EncodeToString([]byte("s3cret parameters")) +
	"\n-----END DSA PARAMETERS-----\n"

// truncated returns the PEM block key without most of its contents.
func truncated(key string) string {
	lines := strings.Split(strings.TrimSpace(key), "\n")

	return strings.Join([]string{lines[0], lines[1], lines[len(lines)-1]}, "\n") + "\n"
}

// assertNoSecret asserts that said holds no line of key, nor passphrase.
func assertNoSecret(t *testing.T, said, key, passphrase string) {
	t.Helper()

	for line := range strings.Lines(key) {
		if line = strings.TrimSpace(line); line != "" {
			assert.NotContains(t, said, line)
		}
	}

	if passphrase != "" {
		assert.NotContains(t, said, passphrase)
	}
}
