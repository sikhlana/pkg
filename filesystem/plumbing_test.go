package filesystem_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/filesystem"
)

// errDriver is the failure tests make a driver return.
var errDriver = errors.New("no route to the files")

// anyContext matches the context a driver is called with.
var anyContext = gomock.Any()

// newController returns a mock controller that checks its mocks' calls as the test ends.
func newController(t *testing.T) *gomock.Controller {
	t.Helper()

	return gomock.NewController(t)
}

// second returns the error of a call that returns something besides.
func second(_ any, err error) error {
	return err
}

// journal records what an app's drivers and services did, in order.
type journal struct {
	mu     sync.Mutex
	events []string
}

func (j *journal) add(event string) {
	j.mu.Lock()
	defer j.mu.Unlock()

	j.events = append(j.events, event)
}

func (j *journal) all() []string {
	j.mu.Lock()
	defer j.mu.Unlock()

	return slices.Clone(j.events)
}

// mockDriver returns a driver that journals each call to it, under name. open replaces what its Open does when it's
// set; without one it gives files of its own in memory.
func mockDriver(
	t *testing.T,
	j *journal,
	name string,
	open func(ctx context.Context) (afero.Fs, error),
) *MockDriver {
	t.Helper()

	driver := NewMockDriver(newController(t))

	driver.EXPECT().Open(anyContext).AnyTimes().DoAndReturn(func(ctx context.Context) (afero.Fs, error) {
		j.add("open " + name)

		if open == nil {
			return afero.NewMemMapFs(), nil
		}

		return open(ctx)
	})
	driver.EXPECT().Close(anyContext).AnyTimes().DoAndReturn(func(context.Context) error {
		j.add("close " + name)

		return nil
	})

	return driver
}

// provideDrivers registers, as the driver name, the drivers the test built, by the disk's name.
func provideDrivers(name string, drivers map[string]*MockDriver) fx.Option {
	return filesystem.ProvideDriver(name, func() func(string, noSections) *MockDriver {
		return func(disk string, _ noSections) *MockDriver { return drivers[disk] }
	})
}

// noSections is the driver sections of an app that lists no driver taking one, besides filesystem's own.
type noSections struct{}

// bucketSection is the section of the tests' own driver.
type bucketSection struct {
	Prefix string `mapstructure:"prefix" validate:"required"`
}

// bucketSections is the driver sections of an app that lists the tests' own driver as bucket.
type bucketSections struct {
	Bucket bucketSection `mapstructure:"bucket" validate:"-"`
}

// appErr returns the error building an app of opts.
func appErr(opts ...fx.Option) error {
	return quietApp(opts...).Err()
}

// quietApp returns an app of opts, for a test in which it fails.
func quietApp(opts ...fx.Option) *fx.App {
	return fx.New(append([]fx.Option{fx.NopLogger}, opts...)...)
}

// provideBucket registers the driver bucket, which checks its section and opens nothing.
func provideBucket() fx.Option {
	return filesystem.ProvideDriver("bucket", func() func(string, bucketSection) (filesystem.Driver, error) {
		return func(_ string, section bucketSection) (filesystem.Driver, error) {
			if err := configvalidator.Validate(&section); err != nil {
				return nil, err
			}

			return &MockDriver{}, nil
		}
	})
}

// provideConfig gives Module cfg as the app's disks.
func provideConfig[S any](cfg filesystem.Config[S]) fx.Option {
	return filesystem.ProvideConfig(func() filesystem.Config[S] { return cfg })
}

// configFile writes text to a config file, and returns its path.
func configFile(t *testing.T, text string) string {
	t.Helper()

	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(text), 0o600))

	return file
}

// provideFile gives Module the filesystem section of a YAML config file holding text, loaded as an app loads it.
func provideFile[S any](t *testing.T, text string) fx.Option {
	t.Helper()

	type appConfig struct {
		Filesystem filesystem.Config[S] `mapstructure:"filesystem"`
	}

	return fx.Options(
		configloader.Provide(configloader.Options[appConfig]{Name: "app", Filename: configFile(t, text)}),
		filesystem.ProvideConfig(func(c appConfig) filesystem.Config[S] { return c.Filesystem }),
	)
}

// serviceParams is what a service that keeps files takes from the graph.
type serviceParams struct {
	fx.In

	Disks     *filesystem.Disks
	Lifecycle fx.Lifecycle
}

// useDisk asks for the named disk while the app is built, as its services do, filling got.
func useDisk(got **filesystem.FS, name string) fx.Option {
	return fx.Invoke(func(p serviceParams) error {
		disk, err := p.Disks.Disk(name)
		*got = disk

		return err
	})
}

// startApp starts an app of opts, stopped when the test ends.
func startApp(t *testing.T, opts ...fx.Option) {
	t.Helper()

	app := fxtest.New(t, opts...)

	app.RequireStart()
	t.Cleanup(app.RequireStop)
}

// diskOver returns a disk named uploads that opens files when lc starts.
func diskOver(t *testing.T, lc fx.Lifecycle, files afero.Fs) *filesystem.FS {
	t.Helper()

	return diskOn(t, lc, mockDriver(t, &journal{}, "uploads", func(context.Context) (afero.Fs, error) {
		return files, nil
	}))
}

// diskOn returns a disk named uploads on driver, which opens when lc starts.
func diskOn(t *testing.T, lc fx.Lifecycle, driver filesystem.Driver) *filesystem.FS {
	t.Helper()

	disks, err := filesystem.New(filesystem.Params{
		Lifecycle: lc,
		Drivers:   map[string]filesystem.Driver{"uploads": driver},
	})
	require.NoError(t, err)

	disk, err := disks.Disk("uploads")
	require.NoError(t, err)

	return disk
}

// openDisk returns an open disk over files, closed when the test ends.
func openDisk(t *testing.T, files afero.Fs) *filesystem.FS {
	t.Helper()

	lc := fxtest.NewLifecycle(t)
	disk := diskOver(t, lc, files)

	lc.RequireStart()
	t.Cleanup(func() { lc.RequireStop() })

	return disk
}

// startedOn returns an open disk on driver, closed when the test ends.
func startedOn(t *testing.T, driver filesystem.Driver) *filesystem.FS {
	t.Helper()

	lc := fxtest.NewLifecycle(t)
	disk := diskOn(t, lc, driver)

	lc.RequireStart()
	t.Cleanup(func() { lc.RequireStop() })

	return disk
}

// info returns what a driver says of something of the given type: a directory, or a file when it's 0.
func info(t *testing.T, kind os.FileMode) os.FileInfo {
	t.Helper()

	dir := t.TempDir()
	name := filepath.Join(dir, "it")

	if kind.IsDir() {
		require.NoError(t, os.Mkdir(name, 0o755))
	} else {
		require.NoError(t, os.WriteFile(name, nil, 0o600))
	}

	about, err := os.Stat(name)
	require.NoError(t, err)

	return about
}
