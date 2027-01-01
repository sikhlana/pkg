package sshclient_test

import (
	"bytes"
	"context"
	"crypto"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
	"golang.org/x/crypto/ssh"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// image is the OpenSSH image the integration test runs, the one testcontainers forwards ports through.
const image = "testcontainers/sshd:1.4.0"

// sshdConfig is the server's config. The users are deploy, for commands and files, tunnel, which may only open
// connections, and single, which gets one session at a time. By default sshd drops some connections at random once ten
// are authenticating, as they are when the subtests start.
const sshdConfig = `
MaxStartups 100:30:200
HostKey /setup/ed25519
HostKey /setup/ecdsa
HostKey /setup/rsa
HostCertificate /setup/ed25519-cert.pub
AuthorizedKeysFile /setup/authorized_keys
AllowTcpForwarding yes
Subsystem sftp internal-sftp

Match User tunnel
	MaxSessions 0

Match User single
	MaxSessions 1
`

// startScript adds the users, with a password since sshd refuses a locked one, then runs sshd.
const startScript = `
for user in deploy tunnel single; do
	adduser -D $user && echo "$user:unused" | chpasswd || exit 1
done
exec /usr/sbin/sshd -D -e -f /setup/sshd_config
`

// openSSH is an OpenSSH server in a container.
type openSSH struct {
	addr     string
	user     crypto.PrivateKey
	hostKeys map[string]ssh.Signer

	// authority signed the certificate of the server's Ed25519 key, for bastion.test.
	authority ssh.Signer
}

// newNetwork returns a network for containers that's removed when the test ends.
func newNetwork(t *testing.T) *testcontainers.DockerNetwork {
	t.Helper()

	on, err := network.New(t.Context())
	testcontainers.CleanupNetwork(t, on)
	require.NoError(t, err)

	return on
}

// startOpenSSH starts an OpenSSH server that's called alias on a network, and terminates it when the test ends. user is
// the key of all its users.
func startOpenSSH(t *testing.T, on *testcontainers.DockerNetwork, alias string, user crypto.PrivateKey) *openSSH {
	t.Helper()

	s := &openSSH{user: user, hostKeys: map[string]ssh.Signer{}, authority: newKey(t, ssh.KeyAlgoRSA)}

	files := map[string][]byte{
		"sshd_config":     []byte(sshdConfig),
		"authorized_keys": ssh.MarshalAuthorizedKey(signer(t, user).PublicKey()),
	}

	for name, algorithm := range map[string]string{
		"ed25519": ssh.KeyAlgoED25519,
		"ecdsa":   ssh.KeyAlgoECDSA256,
		"rsa":     ssh.KeyAlgoRSA,
	} {
		key := newPrivateKey(t, algorithm)
		files[name] = encode(t, key, "")
		s.hostKeys[name] = signer(t, key)
	}

	certified := certify(t, s.hostKeys["ed25519"], s.authority, func(cert *ssh.Certificate) {
		cert.ValidPrincipals = []string{"bastion.test"}
	})
	files["ed25519-cert.pub"] = ssh.MarshalAuthorizedKey(certified.PublicKey())

	var mounted []testcontainers.ContainerFile

	for name, contents := range files {
		mode := int64(0o644) // sshd reads authorized_keys as the user logging in

		if _, private := s.hostKeys[name]; private {
			mode = 0o600
		}

		mounted = append(mounted, testcontainers.ContainerFile{
			Reader: bytes.NewReader(contents), ContainerFilePath: "/setup/" + name, FileMode: mode,
		})
	}

	ctr, err := testcontainers.Run(t.Context(), image,
		testcontainers.WithEntrypoint("sh", "-c", startScript),
		testcontainers.WithFiles(mounted...),
		testcontainers.WithExposedPorts("22/tcp"),
		network.WithNetwork([]string{alias}, on),
		// Docker answers on the mapped port before sshd listens.
		testcontainers.WithWaitStrategy(wait.ForLog("Server listening on 0.0.0.0 port 22")),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	host, err := ctr.Host(t.Context())
	require.NoError(t, err)

	port, err := ctr.MappedPort(t.Context(), "22/tcp")
	require.NoError(t, err)

	s.addr = net.JoinHostPort(host, strconv.Itoa(int(port.Num())))

	return s
}

// spec returns a Spec that connects to addr as user, with a known hosts file of lines.
func (s *openSSH) spec(t *testing.T, addr, user string, lines ...string) sshclient.Spec {
	t.Helper()

	return sshclient.Spec{Config: sshclient.Config{
		Addrs:          []string{addr},
		User:           user,
		Key:            configvalue.Literal(encode(t, s.user, "")),
		KnownHostsFile: knownHosts(t, lines...),
	}}
}

// connectAs connects as user, knowing the server by its Ed25519 key.
func (s *openSSH) connectAs(t *testing.T, user string) *sshclient.Client {
	t.Helper()

	return connect(t, s.spec(t, s.addr, user, hostLine(s.addr, s.hostKeys["ed25519"])))
}

// start runs args on client until ctx ends, returning once it has written its first output, and a channel that gets what
// Run returned.
func start(
	ctx context.Context,
	t *testing.T,
	client *sshclient.Client,
	args []string,
	opts ...sshclient.RunOption,
) <-chan error {
	t.Helper()

	var out syncBuffer

	ran := background(ctx, client, args, append(opts, sshclient.WithStdout(&out))...)

	require.Eventually(t, func() bool { return out.Len() > 0 }, eventually, poll)

	return ran
}

func TestAgainstOpenSSH(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("starts OpenSSH containers")
	}

	on := newNetwork(t)

	// An RSA key also shows that authentication doesn't rest on SHA-1, which OpenSSH no longer accepts.
	user := newPrivateKey(t, ssh.KeyAlgoRSA)
	s := startOpenSSH(t, on, "bastion", user)
	inner := startOpenSSH(t, on, "inner", user)

	t.Run("arguments go through a real shell as given", func(t *testing.T) {
		t.Parallel()

		client := s.connectAs(t, "deploy")

		for _, argument := range []string{"it's", `"double"`, "two words", "a\nb\n\nc", "$(id)", "`id`; ls", "", `\n`, "*"} {
			assert.Equal(t, "["+argument+"]", output(t, client, "printf", "[%s]", argument))
		}
	})

	t.Run("the longest line sent leaves the connection up", func(t *testing.T) {
		t.Parallel()

		client := s.connectAs(t, "deploy")

		// The shell can't take it, which is that command's failure alone.
		err := client.Run(t.Context(), []string{"echo", strings.Repeat("x", 256_000-len("'echo' ''"))})
		require.ErrorContains(t, err, "Argument list too long")
		requireRuns(t, client)

		err = client.Run(t.Context(), []string{"echo", strings.Repeat("x", 256_000)})
		require.ErrorIs(t, err, sshclient.ErrInvalidCommand)
		requireRuns(t, client)
	})

	t.Run("a cancelled program is gone", func(t *testing.T) {
		t.Parallel()

		client := s.connectAs(t, "deploy")
		ctx, cancel := context.WithCancel(t.Context())

		ran := start(ctx, t, client, []string{"sh", "-c", "echo started; exec sleep 4242"})
		require.Contains(t, output(t, client, "ps", "-o", "args"), "sleep 4242")
		cancel()

		require.ErrorIs(t, promptly(t, ran), context.Canceled)
		require.Eventually(t, func() bool {
			return !strings.Contains(output(t, client, "ps", "-o", "args"), "sleep 4242")
		}, eventually, 50*time.Millisecond)
	})

	t.Run("cancelled programs are gone though their clients close at once", func(t *testing.T) {
		t.Parallel()

		// They write without stopping, so the connection closes with some of it unread, and outlive a broken pipe.
		const script = `trap "" PIPE; : flooding; while :; do echo xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx; done`

		for range 40 {
			client := s.connectAs(t, "deploy")
			ctx, cancel := context.WithCancel(t.Context())

			ran := start(ctx, t, client, []string{"sh", "-c", script})

			cancel()
			require.ErrorIs(t, promptly(t, ran), context.Canceled)
			require.NoError(t, client.Close())
		}

		client := s.connectAs(t, "deploy")

		require.Eventually(t, func() bool {
			return !strings.Contains(output(t, client, "ps", "-o", "args"), ": flooding")
		}, eventually, 50*time.Millisecond)
	})

	for name, input := range map[string]func(ctx context.Context) io.Reader{
		"goes on": func(context.Context) io.Reader { return endless{} },
		"ends with the context": func(ctx context.Context) io.Reader {
			return io.MultiReader(strings.NewReader("first half\n"), readerFunc(func([]byte) (int, error) {
				<-ctx.Done()

				return 0, io.EOF
			}))
		},
	} {
		t.Run("a cancelled program doesn't take its input for complete, though the reader "+name, func(t *testing.T) {
			t.Parallel()

			client := s.connectAs(t, "deploy")
			dir := strings.TrimSpace(output(t, client, "mktemp", "-d"))

			const script = `: > "$1.part"; echo started; cat > "$1.part" && mv "$1.part" "$1"`

			for i := range 20 {
				ctx, cancel := context.WithCancel(t.Context())

				ran := start(ctx, t, client, []string{"sh", "-c", script, "sh", dir + "/" + strconv.Itoa(i)},
					sshclient.WithStdin(input(ctx)))

				cancel()
				require.ErrorIs(t, promptly(t, ran), context.Canceled)
			}

			require.Eventually(t, func() bool {
				return !strings.Contains(output(t, client, "ps", "-o", "args"), dir)
			}, eventually, 50*time.Millisecond)

			left := strings.Fields(output(t, client, "ls", dir))
			require.Len(t, left, 20)

			for _, file := range left {
				assert.Contains(t, file, ".part")
			}
		})
	}

	t.Run("a cancelled program that ignores the signal runs on, and so does the client", func(t *testing.T) {
		t.Parallel()

		client := s.connectAs(t, "deploy")
		ctx, cancel := context.WithCancel(t.Context())

		ran := start(ctx, t, client, []string{"sh", "-c", `trap "" TERM; echo started; sleep 5151`})

		cancel()

		require.ErrorIs(t, promptly(t, ran), context.Canceled)
		requireRuns(t, client)
		assert.Contains(t, output(t, client, "ps", "-o", "args"), "sleep 5151")
	})

	t.Run("such a program holds its session until it exits", func(t *testing.T) {
		t.Parallel()

		client := s.connectAs(t, "single")
		ctx, cancel := context.WithCancel(t.Context())

		ran := start(ctx, t, client, []string{"sh", "-c", `trap "" TERM; echo started; sleep 2`})

		cancel()

		require.ErrorIs(t, promptly(t, ran), context.Canceled)
		require.ErrorIs(t, client.Run(t.Context(), []string{"true"}), sshclient.ErrCommandRefused)
		require.Eventually(t, func() bool {
			return client.Run(t.Context(), []string{"true"}) == nil
		}, eventually, 100*time.Millisecond)
	})

	for name, key := range s.hostKeys {
		t.Run("only its "+name+" key is known", func(t *testing.T) {
			t.Parallel()

			requireRuns(t, connect(t, s.spec(t, s.addr, "deploy", hostLine(s.addr, key))))
		})
	}

	t.Run("an RSA authority certified its Ed25519 key", func(t *testing.T) {
		t.Parallel()

		var d net.Dialer

		// The certificate is for a name nothing resolves, and the check goes by the name in the config.
		bastion := sshclient.WithDialContext(func(ctx context.Context, network, _ string) (net.Conn, error) {
			return d.DialContext(ctx, network, s.addr)
		})
		line := markedLine(certAuthority, "*.test", s.authority)

		requireRuns(t, connect(t, s.spec(t, "bastion.test:22", "deploy", line), bastion))
		require.ErrorContains(t, refuse(t, s.spec(t, "other.test:22", "deploy", line), bastion), "principal")
	})

	t.Run("a user who may only open connections", func(t *testing.T) {
		t.Parallel()

		client := s.connectAs(t, "tunnel")

		err := client.Run(t.Context(), []string{"echo", "s3cret"})
		require.ErrorIs(t, err, sshclient.ErrCommandRefused)
		assert.NotContains(t, err.Error(), "s3cret")

		conn, err := client.DialContext(t.Context(), "tcp", "inner:22")
		require.NoError(t, err)

		// sshd answers what isn't SSH in plain text and hangs up, which is a normal end.
		_, err = io.WriteString(conn, "hello\r\n")
		require.NoError(t, err)
		assert.Contains(t, read(t, conn), "Invalid SSH identification string")
	})

	t.Run("a second server through the first", func(t *testing.T) {
		t.Parallel()

		through := sshclient.WithDialContext(s.connectAs(t, "tunnel").DialContext)

		client := connect(
			t,
			inner.spec(t, "inner:22", "deploy", hostLine("inner:22", inner.hostKeys["ed25519"])),
			through,
		)
		requireRuns(t, client)

		err := refuse(t, inner.spec(t, "inner:22", "deploy", hostLine("inner:22", s.hostKeys["ed25519"])), through)
		require.ErrorIs(t, err, sshclient.ErrHostKeyChanged)
	})

	t.Run("files through goph", func(t *testing.T) {
		t.Parallel()

		client := s.connectAs(t, "deploy")
		contents := strings.Repeat("some of it\n", 100_000)
		local := writeFile(t, "report", contents)

		require.NoError(t, client.Goph().Upload(local, "/home/deploy/report"))
		assert.Equal(t, contents, output(t, client, "cat", "/home/deploy/report"))

		back := filepath.Join(t.TempDir(), "back")
		require.NoError(t, client.Goph().Download("/home/deploy/report", back))

		downloaded, err := os.ReadFile(back)
		require.NoError(t, err)
		assert.Equal(t, contents, string(downloaded))
		requireRuns(t, client)
	})
}
