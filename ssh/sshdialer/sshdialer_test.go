package sshdialer_test

import (
	"bytes"
	"database/sql"
	"net"
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
	"go.uber.org/fx/fxtest"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/mysql/mysqlclient"
	"go.saifmahmud.name/pkg/ssh/sshclient"
	"go.saifmahmud.name/pkg/ssh/sshdialer"
)

const (
	// sshdImage is the OpenSSH image, the one testcontainers forwards ports through.
	sshdImage = "testcontainers/sshd:1.4.0"

	mysqlImage = "mysql:8.4"

	// listening is what sshd logs once it takes connections.
	listening = "Server listening on 0.0.0.0 port 22"
)

// startScript adds the user, with a password since sshd refuses a locked one, and runs sshd again whenever it ends.
const startScript = `
adduser -D deploy && echo deploy:unused | chpasswd || exit 1
while :; do
	/usr/sbin/sshd -D -e -f /dev/null -h /setup/host -o AuthorizedKeysFile=/setup/authorized_keys -o AllowTcpForwarding=yes
done
`

// openSSH is an OpenSSH server in a container.
type openSSH struct {
	ctr  *testcontainers.DockerContainer
	addr string
	host key
}

// startOpenSSH starts an OpenSSH server on a network that lets user's holder in, and terminates it when the test ends.
func startOpenSSH(t *testing.T, on *testcontainers.DockerNetwork, user key) *openSSH {
	t.Helper()

	s := &openSSH{host: newKey(t)}

	ctr, err := testcontainers.Run(t.Context(), sshdImage,
		testcontainers.WithEntrypoint("sh", "-c", startScript),
		testcontainers.WithFiles(
			testcontainers.ContainerFile{
				Reader: bytes.NewReader(s.host.pem), ContainerFilePath: "/setup/host", FileMode: 0o600,
			},
			testcontainers.ContainerFile{
				Reader: bytes.NewReader(authorized(user)), ContainerFilePath: "/setup/authorized_keys", FileMode: 0o644,
			},
		),
		testcontainers.WithExposedPorts("22/tcp"),
		network.WithNetwork([]string{"bastion"}, on),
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

// authorized returns the authorized keys file that lets k's holder in.
func authorized(k key) []byte {
	return ssh.MarshalAuthorizedKey(k.signer.PublicKey())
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

// connectionID returns the server's ID for the connection a query of db's used.
func connectionID(t *testing.T, db *sql.DB) int {
	t.Helper()

	var id int

	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT CONNECTION_ID()").Scan(&id))

	return id
}

func TestMySQLThroughOpenSSH(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("starts OpenSSH and MySQL containers")
	}

	on, err := network.New(t.Context())
	testcontainers.CleanupNetwork(t, on)
	require.NoError(t, err)

	// Only the network's containers resolve the name.
	database, err := tcmysql.Run(t.Context(), mysqlImage,
		tcmysql.WithUsername("app"),
		tcmysql.WithPassword("apppass"),
		tcmysql.WithDatabase("orders"),
		network.WithNetwork([]string{"db.internal"}, on),
	)
	testcontainers.CleanupContainer(t, database)
	require.NoError(t, err)

	user := newKey(t)
	s := startOpenSSH(t, on, user)
	path := writeFile(t, "key", string(user.pem))

	cfg := sshclient.Config{
		Addrs:          []string{s.addr},
		User:           "deploy",
		KnownHostsFile: writeFile(t, "known_hosts", knownhosts.Line([]string{s.addr}, s.host.signer.PublicKey())),
	}
	require.NoError(t, cfg.Key.UnmarshalText([]byte("file://"+path)))

	b := build(t, cfg, sshdialer.Settings{}, &logs{})
	lc := fxtest.NewLifecycle(t)

	dialers, err := dialer.New(dialer.Params{Lifecycle: lc, Backends: map[string]dialer.Backend{"private": b}})
	require.NoError(t, err)

	db, err := mysqlclient.NewProvider(mysqlclient.ProviderParams{Dialers: dialers})(mysqlclient.Spec{
		Config: mysqlclient.Config{
			Host:     "db.internal",
			User:     "root",
			Password: configvalue.Literal("apppass"),
			Database: "orders",
			Dialer:   "private",
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	first := connectionID(t, db)
	assert.Equal(t, first, connectionID(t, db), "it's idle in the pool between queries")

	// Nothing else tells when this side has heard of the loss.
	witness, err := b.DialContext(t.Context(), "tcp", "db.internal:3306")
	require.NoError(t, err)

	s.restart(t)
	requireLostAtLast(t, witness)

	second := connectionID(t, db)
	assert.NotEqual(t, first, second, "the query went to a new connection, and nobody saw an error")

	rotated := newKey(t)
	require.NoError(t, os.WriteFile(path, rotated.pem, 0o600))
	require.NoError(t, s.ctr.CopyToContainer(t.Context(), authorized(rotated), "/setup/authorized_keys", 0o644))

	witness, err = b.DialContext(t.Context(), "tcp", "db.internal:3306")
	require.NoError(t, err)

	s.restart(t)
	requireLostAtLast(t, witness)

	assert.NotEqual(t, second, connectionID(t, db))
}

// requireLostAtLast requires that conn is lost, once what had arrived on it has been read.
func requireLostAtLast(t *testing.T, conn net.Conn) {
	t.Helper()

	for {
		if _, err := conn.Read(make([]byte, 1)); err != nil {
			require.ErrorIs(t, err, sshclient.ErrConnectionLost)
			require.NoError(t, conn.Close())

			return
		}
	}
}
