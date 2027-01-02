package filesystemtest_test

import (
	"os"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/filesystem"
	"go.saifmahmud.name/pkg/testing/filesystemtest"
)

func TestADriverThatOpensLateIsClosed(t *testing.T) {
	t.Parallel()

	var giveUp func()

	given := &counted{Driver: memoryWith(func(files afero.Fs) afero.Fs {
		giveUp() // While it's opening.

		return files
	})(t)}

	var driver filesystem.Driver

	driver, giveUp = filesystemtest.Watched(given)

	_, err := driver.Open(t.Context())
	require.Error(t, err)
	assert.Equal(t, 1, given.opened)
	assert.Equal(t, 1, given.closed)
}

func TestAFileThatOpensLateIsClosed(t *testing.T) {
	t.Parallel()

	var giveUp func()

	closed := make(chan struct{})

	driver, giveUp := filesystemtest.Watched(memoryWith(func(files afero.Fs) afero.Fs {
		return openedWith(files, func(file afero.File, _ int) afero.File {
			giveUp() // While it's opening.

			return closesOnce{File: file, done: closed}
		})
	})(t))

	files, err := driver.Open(t.Context())
	require.NoError(t, err)

	_, err = files.OpenFile("a.txt", os.O_WRONLY|os.O_CREATE, 0o600)
	require.Error(t, err)

	select {
	case <-closed:
	default:
		assert.Fail(t, "the file is still open")
	}

	require.NoError(t, driver.Close(t.Context()))
}
