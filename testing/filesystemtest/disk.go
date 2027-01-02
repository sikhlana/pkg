package filesystemtest

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/filesystem"
)

// quiet is a [testing.T] without the lines fx logs for each hook it runs.
type quiet struct{ *testing.T }

// Logf drops the line.
func (quiet) Logf(string, ...any) {}

// New returns a disk for the code t tests: open, empty, kept in memory, its own, and closed when t ends. It refuses what a
// directory on a disk would, as [filesystem.Memory] does, and has none of the limits [Conformance] has.
func New(t *testing.T) *filesystem.FS {
	t.Helper()

	disk, lc := diskOver(t, filesystem.NewMemory())

	lc.RequireStart()
	t.Cleanup(func() { lc.RequireStop() })

	return disk
}

// diskOver returns a disk over driver, and the lifecycle that opens and closes it.
func diskOver(t *testing.T, driver filesystem.Driver) (*filesystem.FS, *fxtest.Lifecycle) {
	t.Helper()

	lc := fxtest.NewLifecycle(quiet{t})

	disks, err := filesystem.New(filesystem.Params{
		Lifecycle: lc,
		Drivers:   map[string]filesystem.Driver{diskName: driver},
	})
	require.NoError(t, err)

	disk, err := disks.Disk(diskName)
	require.NoError(t, err)

	return disk, lc
}
