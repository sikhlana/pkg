package filesystemtest_test

import (
	"bytes"
	"io/fs"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/filesystem"
	"go.saifmahmud.name/pkg/testing/filesystemtest"
)

// receipts is code that keeps files on a disk.
type receipts struct{ disk *filesystem.FS }

func (r receipts) store(number, text string) error {
	if err := r.disk.MkdirAll("receipts", 0o755); err != nil {
		return err
	}

	return r.disk.WriteFile("receipts/"+number+".txt", []byte(text), 0o600)
}

func TestNewIsADiskOfTheTestsOwn(t *testing.T) {
	t.Parallel()

	for _, number := range []string{"1", "2", "3"} {
		t.Run(number, func(t *testing.T) {
			t.Parallel()

			disk := filesystemtest.New(t)
			require.NoError(t, receipts{disk: disk}.store(number, "for "+number))

			got, err := disk.ReadFile("receipts/" + number + ".txt")
			require.NoError(t, err)
			assert.Equal(t, "for "+number, string(got))

			stored, err := disk.ReadDir("receipts")
			require.NoError(t, err)
			assert.Len(t, stored, 1, "no other test's are there")
		})
	}
}

func TestNewTakesAFileOfAnySize(t *testing.T) {
	t.Parallel()

	disk := filesystemtest.New(t)
	contents := bytes.Repeat([]byte("a line\n"), filesystemtest.MostBytes/5)
	require.NoError(t, disk.WriteFile("big", contents, 0o600))

	got, err := disk.ReadFile("big")
	require.NoError(t, err)
	assert.True(t, bytes.Equal(contents, got), "%d bytes read for %d", len(got), len(contents))
}

func TestNewClosesWithItsTest(t *testing.T) {
	var disk *filesystem.FS

	t.Run("a test", func(t *testing.T) {
		disk = filesystemtest.New(t)

		_, err := disk.ReadFile("missing")
		require.ErrorIs(t, err, fs.ErrNotExist)
	})

	_, err := disk.ReadFile("missing")
	require.ErrorIs(t, err, filesystem.ErrNotStarted)
}
