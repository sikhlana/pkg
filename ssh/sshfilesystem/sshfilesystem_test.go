package sshfilesystem_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/filesystem"
	"go.saifmahmud.name/pkg/ssh/sshclient"
	"go.saifmahmud.name/pkg/ssh/sshfilesystem"
	"go.saifmahmud.name/pkg/testing/filesystemtest"
)

const (
	// sshdImage is the OpenSSH image, the one testcontainers forwards ports through.
	sshdImage = "testcontainers/sshd:1.4.0"

	// listening is what sshd logs once it takes connections.
	listening = "Server listening on 0.0.0.0 port 22"
)

// sshdConfig is the server's config. Everyone gets SFTP, and jailed is confined to a directory. By default sshd drops some
// connections at random once ten are authenticating.
const sshdConfig = `
MaxStartups 100:30:200
HostKey /setup/host
AuthorizedKeysFile /setup/authorized_keys
PermitRootLogin yes
Subsystem sftp internal-sftp

Match User jailed
	ChrootDirectory /srv/jail
	ForceCommand internal-sftp
`

// startScript adds the users, with a password since sshd refuses a locked one, and the files the tests look for, then runs
// sshd again whenever it ends.
const startScript = `
for user in deploy jailed; do
	adduser -D $user && echo "$user:unused" | chpasswd || exit 1
done
mkdir -p /srv/jail/files /root/disks /home/deploy/disks /home/deploy/uploads/latin
chown jailed /srv/jail/files
ln -s /etc /srv/jail/files/out
ln -s /etc /home/deploy/uploads/out
ln -s nowhere /home/deploy/uploads/broken
echo figures > "/home/deploy/uploads/latin/$(printf 'caf\351')"
echo secret > /home/deploy/uploads/secret && chmod 600 /home/deploy/uploads/secret
mkfifo /home/deploy/uploads/pipe
chown deploy /home/deploy/disks /home/deploy/uploads /home/deploy/uploads/pipe
while :; do
	/usr/sbin/sshd -D -e -f /setup/sshd_config
done
`

// openSSH is an OpenSSH server in a container.
type openSSH struct {
	ctr  *testcontainers.DockerContainer
	addr string
	host key
	user key
}

// startOpenSSH starts an OpenSSH server, and terminates it when the test ends.
func startOpenSSH(t *testing.T) *openSSH {
	t.Helper()

	s := &openSSH{host: newKey(t), user: newKey(t)}

	setup := func(name string, contents []byte, mode int64) testcontainers.ContainerFile {
		return testcontainers.ContainerFile{
			Reader: bytes.NewReader(contents), ContainerFilePath: "/setup/" + name, FileMode: mode,
		}
	}

	ctr, err := testcontainers.Run(t.Context(), sshdImage,
		testcontainers.WithEntrypoint("sh", "-c", startScript),
		testcontainers.WithFiles(
			setup("sshd_config", []byte(sshdConfig), 0o644),
			setup("host", s.host.pem, 0o600),
			setup("authorized_keys", ssh.MarshalAuthorizedKey(s.user.signer.PublicKey()), 0o644),
		),
		testcontainers.WithExposedPorts("22/tcp"),
		// Docker answers on the mapped port before sshd listens.
		testcontainers.WithWaitStrategy(wait.ForLog(listening)),
	)
	testcontainers.CleanupContainer(t, ctr)
	require.NoError(t, err)

	host, err := ctr.Host(t.Context())
	require.NoError(t, err)

	port, err := ctr.MappedPort(t.Context(), "22/tcp")
	require.NoError(t, err)

	s.ctr, s.addr = ctr, net.JoinHostPort(host, strconv.Itoa(int(port.Num())))

	return s
}

// restart kills the server with every connection it has, and waits until another listens in its place.
func (s *openSSH) restart(t *testing.T) {
	t.Helper()

	code, _, err := s.ctr.Exec(t.Context(), []string{"pkill", "-9", "sshd"})
	require.NoError(t, err)
	require.Zero(t, code)
	require.Eventually(t, func() bool {
		code, _, err = s.ctr.Exec(t.Context(), []string{"nc", "-z", "127.0.0.1", "22"})

		return err == nil && code == 0
	}, eventually, poll)
}

// driver returns the driver of a disk at root, as user.
func (s *openSSH) driver(t *testing.T, user, root string) *sshfilesystem.Driver {
	t.Helper()

	return build(t, sshfilesystem.Config{
		Root: root,
		Client: sshclient.Config{
			Addrs: []string{s.addr},
			User:  user,
			Key:   configvalue.Literal(s.user.pem),
			KnownHostsFile: writeFile(t, "known_hosts",
				knownhosts.Line([]string{s.addr}, s.host.signer.PublicKey())),
		},
	}, sshfilesystem.Settings{}, &logs{})
}

func TestOpenSSH(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("starts an OpenSSH container")
	}

	s := startOpenSSH(t)

	// It restarts the server, which ends everyone's connection, so it comes first and by itself.
	t.Run("a server that restarts", func(t *testing.T) { restarts(t, s) })

	// root may change owners, which the suite then checks too.
	for _, user := range []string{"deploy", "root"} {
		t.Run("the suite as "+user, func(t *testing.T) {
			t.Parallel()

			var disks atomic.Int64

			all := open(t, s.driver(t, user, "disks"))

			filesystemtest.Conformance(t, func(t *testing.T) filesystem.Driver {
				t.Helper()

				root := strconv.FormatInt(disks.Add(1), 10)
				require.NoError(t, all.Mkdir(root, 0o700))

				return s.driver(t, user, "disks/"+root)
			})
		})
	}

	t.Run("a root from where the user starts", func(t *testing.T) {
		t.Parallel()

		relative, absolute := open(
			t,
			s.driver(t, "deploy", "uploads"),
		), open(
			t,
			s.driver(t, "deploy", "/home/deploy/uploads"),
		)

		require.NoError(t, afero.WriteFile(relative, "a.txt", []byte("alpha"), 0o600))

		got, err := afero.ReadFile(absolute, "a.txt")
		require.NoError(t, err)
		assert.Equal(t, "alpha", string(got))

		_, err = s.driver(t, "deploy", "missing").Open(t.Context())
		require.ErrorIs(t, err, fs.ErrNotExist)
	})

	t.Run("a user confined to a directory", func(t *testing.T) {
		t.Parallel()

		confined, free := open(t, s.driver(t, "jailed", "/files")), open(t, s.driver(t, "deploy", "uploads"))

		require.NoError(t, afero.WriteFile(confined, "a.txt", []byte("alpha"), 0o600))

		got, err := afero.ReadFile(confined, "a.txt")
		require.NoError(t, err)
		assert.Equal(t, "alpha", string(got))

		// Only the server keeps a link from leading out of the root.
		_, err = confined.Stat("out/passwd")
		require.ErrorIs(t, err, fs.ErrNotExist)

		_, err = free.Stat("out/passwd")
		require.NoError(t, err)
	})

	t.Run("a name that isn't UTF-8", func(t *testing.T) {
		t.Parallel()

		files := open(t, s.driver(t, "deploy", "uploads"))

		infos, err := afero.ReadDir(files, "latin")
		require.NoError(t, err)
		require.Len(t, infos, 1)
		assert.Equal(t, "caf\xe9", infos[0].Name())

		got, err := afero.ReadFile(files, "latin/"+infos[0].Name())
		require.NoError(t, err)
		assert.Equal(t, "figures\n", string(got))
	})

	t.Run("one of a file's two times", func(t *testing.T) {
		t.Parallel()

		files := open(t, s.driver(t, "deploy", "uploads"))
		require.NoError(t, afero.WriteFile(files, "timed", nil, 0o600))

		one, two, three := time.Unix(1_000_000_000, 0), time.Unix(1_100_000_000, 0), time.Unix(1_200_000_000, 0)

		for _, tc := range []struct{ accessed, modified, wantAccessed, wantModified time.Time }{
			{one, two, one, two},
			{three, time.Time{}, three, two},
			{time.Time{}, one, three, one},
		} {
			require.NoError(t, files.Chtimes("timed", tc.accessed, tc.modified))

			info, err := files.Stat("timed")
			require.NoError(t, err)

			about, ok := info.Sys().(*sftp.FileStat)
			require.True(t, ok)
			assert.EqualValues(t, tc.wantAccessed.Unix(), about.Atime)
			assert.EqualValues(t, tc.wantModified.Unix(), about.Mtime)
		}
	})

	t.Run("a named pipe beside a download", func(t *testing.T) {
		t.Parallel()

		contents := text(4 << 20)

		files := open(t, s.driver(t, "deploy", "uploads"))
		require.NoError(t, afero.WriteFile(files, "beside", []byte(contents), 0o600))

		// It ends with the disk: closing it would wait for a server that waits in the pipe.
		file, err := files.Open("beside")
		require.NoError(t, err)

		var (
			got     strings.Builder
			pipeErr error
		)

		requireEnds(t, "the download", func() {
			_, err = io.Copy(&during{w: &got, do: func() { pipeErr = second(files.Open("pipe")) }}, file)
		})
		require.NoError(t, err)
		require.ErrorIs(t, pipeErr, errors.ErrUnsupported)
		assert.Equal(t, len(contents), got.Len())
	})

	t.Run("a parent that's a link to nowhere", func(t *testing.T) {
		t.Parallel()

		files := open(t, s.driver(t, "deploy", "uploads"))

		for _, name := range []string{"broken", "broken/sub"} {
			require.ErrorIs(t, files.MkdirAll(name, 0o700), syscall.ENOTDIR)
		}
	})

	t.Run("a file the user may not read", func(t *testing.T) {
		t.Parallel()

		files := open(t, s.driver(t, "deploy", "uploads"))

		_, err := files.Open("secret")
		require.ErrorIs(t, err, fs.ErrPermission)

		_, err = files.Stat("secret")
		require.NoError(t, err)
	})
}

// restarts checks a server that restarts between two calls, and during a download.
func restarts(t *testing.T, s *openSSH) {
	t.Helper()

	contents := strings.Repeat("0123456789abcdef", 1<<20)

	files := open(t, s.driver(t, "deploy", "uploads"))
	require.NoError(t, afero.WriteFile(files, "large", []byte(contents), 0o600))

	s.restart(t)

	_, err := files.Stat("large")

	// It can be lost for a moment before the disk knows.
	if errors.Is(err, sshfilesystem.ErrConnectionLost) {
		_, err = files.Stat("large")
	}

	require.NoError(t, err)

	file, err := files.Open("large")
	require.NoError(t, err)

	var got bytes.Buffer

	n, err := io.Copy(&during{w: &got, do: func() { s.restart(t) }}, file)
	requireLost(t, err)
	assert.Less(t, n, int64(len(contents)))
	assert.True(t, strings.HasPrefix(contents, got.String()))
	requireLost(t, file.Close())

	again, err := afero.ReadFile(files, "large")
	require.NoError(t, err)
	assert.Equal(t, contents, string(again))

	// A file there is no room for an answer about has to say so as well.
	_, err = files.OpenFile("large", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	require.ErrorIs(t, err, fs.ErrExist, fmt.Sprint(err))
}
