package filesystem_test

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/filesystem"
)

// bucket is a driver of an app's own, over an afero backend.
type bucket struct{ backend afero.Fs }

func (b bucket) Open(context.Context) (afero.Fs, error) { return b.backend, nil }

func (bucket) Close(context.Context) error { return nil }

func TestAnAppsOwnDriver(t *testing.T) {
	t.Parallel()

	var (
		backend = afero.NewMemMapFs()
		built   []string
		archive *filesystem.FS
	)

	require.NoError(t, backend.Mkdir("years", 0o755))

	startApp(t, filesystem.Module, filesystem.ProvideLocal(),
		filesystem.ProvideDriver("bucket", func() func(string, bucketSection) (filesystem.Driver, error) {
			return func(name string, section bucketSection) (filesystem.Driver, error) {
				if err := configvalidator.Validate(&section); err != nil {
					return nil, err
				}

				built = append(built, name+" under "+section.Prefix)

				return bucket{backend: afero.NewBasePathFs(backend, section.Prefix)}, nil
			}
		}),
		provideFile[bucketSections](t, `
filesystem:
  archive:
    driver: bucket
    bucket: {prefix: years}
`),
		filesystem.ProvideDisk("archive"), useDisk(&archive, "archive"))

	require.NoError(t, archive.WriteFile("2027.txt", []byte("x"), 0o600))

	got, err := afero.ReadFile(backend, "years/2027.txt")
	require.NoError(t, err)
	assert.Equal(t, "x", string(got))
	assert.Equal(t, []string{"archive under years"}, built)
}

func TestTheOnlyDriverListed(t *testing.T) {
	t.Parallel()

	var uploads *filesystem.FS

	startApp(t, filesystem.Module, filesystem.ProvideMemory(),
		filesystem.ProvideDisk("uploads"), useDisk(&uploads, "uploads"))

	require.NoError(t, uploads.WriteFile("a.txt", []byte("x"), 0o600))

	got, err := uploads.ReadFile("a.txt")
	require.NoError(t, err)
	assert.Equal(t, "x", string(got))
}

func TestADriverThatIsNotListed(t *testing.T) {
	t.Parallel()

	err := appErr(filesystem.Module, filesystem.ProvideLocal(), filesystem.ProvideDisk("uploads"),
		provideConfig(filesystem.Config[noSections]{"uploads": {Driver: "memory"}}))

	require.ErrorIs(t, err, filesystem.ErrUndeclared)
	assert.ErrorContains(t, err, `filesystem.uploads.driver "memory" names no declared driver; declared: local`)
}

func TestSeveralDriversAndNoChoice(t *testing.T) {
	t.Parallel()

	err := appErr(filesystem.Module, filesystem.ProvideLocal(), filesystem.ProvideMemory(),
		filesystem.ProvideDisk("uploads"),
		provideConfig(filesystem.Config[noSections]{"uploads": {Local: filesystem.LocalConfig{Root: "/tmp"}}}))

	require.ErrorIs(t, err, filesystem.ErrChoiceRequired)
	assert.ErrorContains(t, err, "filesystem.uploads.driver is unset, and more than one driver is declared; "+
		"declared: local, memory")
}

func TestAMistypedDriverOnADiskNobodyUses(t *testing.T) {
	t.Parallel()

	err := appErr(filesystem.Module, filesystem.ProvideLocal(), filesystem.ProvideMemory(),
		filesystem.ProvideDisk("uploads"),
		provideConfig(filesystem.Config[noSections]{"uploads": {Driver: "lcoal"}}))

	require.ErrorIs(t, err, filesystem.ErrUndeclared)
	assert.ErrorContains(t, err, `filesystem.uploads.driver "lcoal" names no declared driver; declared: local, memory`)
}

func TestOurDriversListedTwice(t *testing.T) {
	t.Parallel()

	for _, provide := range []func() fx.Option{filesystem.ProvideLocal, filesystem.ProvideMemory} {
		require.ErrorIs(t, appErr(filesystem.Module, provide(), provide()), filesystem.ErrDuplicateDriver)
	}
}

func TestEnvironmentsDifferByDriverAlone(t *testing.T) {
	t.Parallel()

	for _, driver := range []string{"local", "memory"} {
		t.Run(driver, func(t *testing.T) {
			t.Parallel()

			var uploads *filesystem.FS

			dir := t.TempDir()

			startApp(t, filesystem.Module, filesystem.ProvideLocal(), filesystem.ProvideMemory(),
				provideFile[noSections](t, `
filesystem:
  uploads:
    driver: `+driver+`
    local: {root: "`+dir+`"}
`),
				filesystem.ProvideDisk("uploads"), useDisk(&uploads, "uploads"))

			require.NoError(t, uploads.WriteFile("a.txt", []byte("x"), 0o600))

			got, err := uploads.ReadFile("a.txt")
			require.NoError(t, err)
			assert.Equal(t, "x", string(got))

			_, err = os.Stat(filepath.Join(dir, "a.txt"))

			if driver == "local" {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, fs.ErrNotExist, "nothing was written to the directory")
			}
		})
	}
}

func TestAnIncompleteLocalSection(t *testing.T) {
	t.Parallel()

	opts := fx.Options(filesystem.Module, filesystem.ProvideLocal(),
		provideFile[noSections](t, "filesystem:\n  uploads:\n    driver: local\n"),
		filesystem.ProvideDisk("uploads"))

	startApp(t, opts)

	var uploads *filesystem.FS

	assert.ErrorContains(t, appErr(opts, useDisk(&uploads, "uploads")), "filesystem.uploads.local.root: fails required")
}

func TestAReadInAConstructor(t *testing.T) {
	t.Parallel()

	var failed error

	startApp(t, filesystem.Module, filesystem.ProvideMemory(), filesystem.ProvideDisk("uploads"),
		fx.Invoke(func(p serviceParams) error {
			uploads, err := p.Disks.Disk("uploads")
			if err != nil {
				return err
			}

			_, failed = uploads.ReadFile("a.txt")

			return nil
		}))

	require.ErrorIs(t, failed, filesystem.ErrNotStarted)
}

func TestTwoServicesAndOneFile(t *testing.T) {
	t.Parallel()

	var one, two *filesystem.FS

	startApp(t, filesystem.Module, filesystem.ProvideMemory(), filesystem.ProvideDisk("uploads"),
		useDisk(&one, "uploads"), useDisk(&two, "uploads"))

	require.NoError(t, one.WriteFile("a.txt", []byte("x"), 0o600))

	got, err := two.ReadFile("a.txt")
	require.NoError(t, err)
	assert.Equal(t, "x", string(got))
}

func TestAServicesHooksHaveItsDisk(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "template.txt"), []byte("Dear"), 0o600))

	var atStart []byte

	app := fxtest.New(t,
		// The service comes first, since the order an app lists its modules in mustn't matter.
		fx.Invoke(func(p serviceParams) error {
			reports, err := p.Disks.Disk("reports")

			p.Lifecycle.Append(fx.StartStopHook(
				func() error {
					var readErr error

					atStart, readErr = reports.ReadFile("template.txt")

					return readErr
				},
				func() error { return reports.WriteFile("last.txt", []byte("bye"), 0o600) },
			))

			return err
		}),
		filesystem.Module, filesystem.ProvideLocal(), filesystem.ProvideDisk("reports"),
		provideConfig(filesystem.Config[noSections]{"reports": {Local: filesystem.LocalConfig{Root: dir}}}))

	app.RequireStart()
	assert.Equal(t, "Dear", string(atStart))
	app.RequireStop()

	last, err := os.ReadFile(filepath.Join(dir, "last.txt"))
	require.NoError(t, err)
	assert.Equal(t, "bye", string(last))

	atStart = nil

	app.RequireStart()
	assert.Equal(t, "Dear", string(atStart), "a second start has the disk again")
	app.RequireStop()
}

func TestAVolumeThatIsNotMounted(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "volume")

	var uploads, reports *filesystem.FS

	app := quietApp(filesystem.Module, filesystem.ProvideLocal(),
		filesystem.ProvideDisk("uploads"), filesystem.ProvideDisk("reports"),
		provideConfig(filesystem.Config[noSections]{
			"uploads": {Local: filesystem.LocalConfig{Root: t.TempDir()}},
			"reports": {Local: filesystem.LocalConfig{Root: missing}},
		}),
		useDisk(&uploads, "uploads"), useDisk(&reports, "reports"))
	require.NoError(t, app.Err())

	err := app.Start(t.Context())

	require.ErrorContains(t, err, "opening disk reports: ")
	require.ErrorContains(t, err, missing)
	require.NotContains(t, err.Error(), "uploads")
	require.ErrorIs(
		t,
		uploads.WriteFile("a.txt", nil, 0o600),
		filesystem.ErrNotStarted,
		"the one that opened is closed",
	)

	_, err = os.Stat(missing)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

// ourDisks returns an open disk on each of our drivers, holding the file a.txt and the directory dir with b.txt in it.
func ourDisks(t *testing.T) map[string]*filesystem.FS {
	t.Helper()

	local, _ := localDisk(t)
	require.NoError(t, local.WriteFile("a.txt", []byte("alpha"), 0o640))
	require.NoError(t, local.WriteReader("dir/b.txt", strings.NewReader("beta")))

	return map[string]*filesystem.FS{"local": local, "memory": memoryDisk(t)}
}

func TestAFileWhereADirectoryShouldBeIsNotTakenForTheFileToWrite(t *testing.T) {
	t.Parallel()

	for driver, disk := range ourDisks(t) {
		for what, err := range map[string]error{
			"MkdirAll over a file":         disk.MkdirAll("a.txt", 0o755),
			"MkdirAll under one":           disk.MkdirAll("a.txt/c/d", 0o755),
			"WriteReader under one":        disk.WriteReader("a.txt/c", strings.NewReader("x")),
			"SafeWriteReader under one":    disk.SafeWriteReader("a.txt/c", strings.NewReader("x")),
			"SafeWriteReader, two beneath": disk.SafeWriteReader("a.txt/c/d", strings.NewReader("x")),
			"Mkdir under one":              disk.Mkdir("a.txt/c", 0o755),
			"OpenFile, exclusively, under one": second(
				disk.OpenFile("a.txt/c", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)),
		} {
			require.Error(t, err, "%s: %s", driver, what)
			require.NotErrorIs(
				t,
				err,
				fs.ErrExist,
				"%s: %s: nothing is there, so it isn't already stored",
				driver,
				what,
			)
		}

		// Where something is there, it's told.
		require.ErrorIs(t, disk.SafeWriteReader("a.txt", strings.NewReader("x")), fs.ErrExist, driver)
		require.ErrorIs(t, disk.Mkdir("a.txt", 0o755), fs.ErrExist, driver)
	}
}

func TestANameUnderAFileIsOneWhereNothingIs(t *testing.T) {
	t.Parallel()

	for driver, disk := range ourDisks(t) {
		for _, name := range []string{"a.txt/c", "/a.txt/c/d", "dir/b.txt/c"} {
			failures := map[string]error{
				"Rename":        disk.Rename(name, "elsewhere"),
				"Rename over":   disk.Rename(name, "a.txt"),
				"Rename itself": disk.Rename(name, name),
				"ReadFile":      second(disk.ReadFile(name)),
				"ReadDir":       second(disk.ReadDir(name)),
				"IsDir":         second(disk.IsDir(name)),
				"IsEmpty":       second(disk.IsEmpty(name)),
				"Append":        second(disk.OpenFile(name, os.O_WRONLY|os.O_APPEND, 0)),
			}

			for method, call := range calls() {
				switch method {
				case "Create", "Mkdir", "MkdirAll", "Rename to", "RemoveAll":
				default:
					failures[method] = call(disk, name)
				}
			}

			for what, err := range failures {
				require.ErrorIs(t, err, fs.ErrNotExist, "%s: %s of %s", driver, what, name)
				require.True(t, os.IsNotExist(err), "%s: %s of %s, as older code asks", driver, what, name)
				require.ErrorContains(t, err, strings.TrimPrefix(name, "/"), "%s: %s", driver, what)
			}
		}

		// What's there and isn't a directory is another matter, and so is creating something under it.
		for what, err := range map[string]error{
			"Rename a directory over a file": disk.Rename("dir", "a.txt"),
			"Rename a file under a file":     disk.Rename("dir/b.txt", "a.txt/b.txt"),
			"ReadDir of a file":              second(disk.ReadDir("a.txt")),
			"Create under a file":            second(disk.Create("a.txt/c")),
		} {
			require.Error(t, err, "%s: %s", driver, what)
			require.NotErrorIs(t, err, fs.ErrNotExist, "%s: %s", driver, what)
		}
	}
}

func TestChmodPassesTheSpecialBitsOn(t *testing.T) {
	t.Parallel()

	for driver, disk := range ourDisks(t) {
		require.NoError(t, disk.Chmod("dir", 0o750|fs.ModeSticky), driver)

		about, err := disk.Stat("dir")
		require.NoError(t, err, driver)
		assert.Equal(t, fs.ModeDir|fs.ModeSticky|0o750, about.Mode(), driver)
	}
}

func TestDisksByHand(t *testing.T) {
	t.Parallel()

	lc := fxtest.NewLifecycle(t)

	disks, err := filesystem.New(filesystem.Params{
		Lifecycle: lc,
		Drivers: map[string]filesystem.Driver{
			"uploads": filesystem.NewMemory(),
			"reports": filesystem.NewLocal(filesystem.LocalConfig{Root: t.TempDir()}),
		},
	})
	require.NoError(t, err)

	uploads, err := disks.Disk("uploads")
	require.NoError(t, err)

	reports, err := disks.Disk("reports")
	require.NoError(t, err)

	lc.RequireStart()
	t.Cleanup(func() { lc.RequireStop() })

	require.NoError(t, uploads.WriteFile("a.txt", []byte("x"), 0o600))

	// A file is copied from one disk to the other with io.Copy.
	from, err := uploads.Open("a.txt")
	require.NoError(t, err)

	to, err := reports.Create("b.txt")
	require.NoError(t, err)

	n, err := io.Copy(to, from)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	require.NoError(t, to.Close())

	got, err := reports.ReadFile("b.txt")
	require.NoError(t, err)
	assert.Equal(t, "x", string(got))
}
