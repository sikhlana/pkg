package sshfilesystem_test

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/pkg/sftp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// TestTheTestServerServesAPlainClient checks the server every other test relies on, with pkg/sftp's own client.
func TestTheTestServerServesAPlainClient(t *testing.T) {
	t.Parallel()

	s := startServer(t)
	s.set(func(s *server) { s.lacks = []string{posixRename} })
	require.NoError(t, os.WriteFile(filepath.Join(s.root, "a.txt"), []byte("alpha"), 0o600))

	connect := sshclient.NewProvider(sshclient.ProviderParams{})

	conn, err := connect(t.Context(), sshclient.Spec{Config: s.config(t).Client})
	require.NoError(t, err)

	defer conn.Close()

	client, err := sftp.NewClient(conn.SSH())
	require.NoError(t, err)

	_, renames := client.HasExtension(posixRename)
	assert.False(t, renames)

	_, links := client.HasExtension("hardlink@openssh.com")
	assert.True(t, links, "the other extensions stay")

	file, err := client.Open("uploads/a.txt")
	require.NoError(t, err)

	got, err := io.ReadAll(file)
	require.NoError(t, err)
	assert.Equal(t, "alpha", string(got))

	s.when(fxSetstat, deny)
	require.ErrorIs(t, client.Chmod("uploads/a.txt", 0o644), os.ErrPermission)

	s.when(fxStat, endSession)

	_, err = client.Stat("uploads/a.txt")
	require.ErrorIs(t, err, sftp.ErrSSHFxConnectionLost)
	assert.Equal(t, 1, s.seen())
}
