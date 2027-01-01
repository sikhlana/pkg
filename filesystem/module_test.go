package filesystem_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/filesystem"
)

// provideNamed registers a driver under name that nothing opens.
func provideNamed(t *testing.T, name string) fx.Option {
	t.Helper()

	return provideDrivers(name, map[string]*MockDriver{"uploads": NewMockDriver(newController(t))})
}

func TestModuleMistypedDiskFailsStartup(t *testing.T) {
	t.Parallel()

	// Two drivers, so uploads and reports have problems of their own: the mistyped key is the one to hear of first.
	err := appErr(filesystem.Module, provideNamed(t, "bucket"), provideNamed(t, "share"),
		filesystem.ProvideDisk("uploads"), filesystem.ProvideDisk("reports"),
		provideFile[noSections](t, "filesystem:\n  upload:\n    driver: bucket\n"))

	require.ErrorIs(t, err, filesystem.ErrUndeclared)
	assert.ErrorContains(t, err, "filesystem.upload names no declared disk; declared: reports, uploads")
}

func TestModuleDiskDeclaredTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(filesystem.Module, provideNamed(t, "bucket"),
		fx.Module("one", filesystem.ProvideDisk("uploads")), fx.Module("two", filesystem.ProvideDisk("uploads")))

	require.ErrorIs(t, err, filesystem.ErrDuplicateDisk)
	assert.ErrorContains(t, err, `duplicate disk name: "uploads"`)
}

func TestModuleDiskWithAnInvalidNameFailsStartup(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "Uploads", "my.uploads", "a:b"} {
		err := appErr(filesystem.Module, provideNamed(t, "bucket"), filesystem.ProvideDisk(name))

		require.ErrorIs(t, err, filesystem.ErrInvalidName, name)
	}
}

func TestModuleDriverRegisteredTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(filesystem.Module, provideNamed(t, "sftp"), provideNamed(t, "sftp"))

	require.ErrorIs(t, err, filesystem.ErrDuplicateDriver)
	assert.ErrorContains(t, err, `duplicate driver name: "sftp"`)
}

func TestModuleDriverThatResolvesToNoneFailsStartup(t *testing.T) {
	t.Parallel()

	bucket, share := provideNamed(t, "bucket"), provideNamed(t, "share")

	cases := map[string]struct {
		drivers fx.Option
		driver  string
		err     error
		message string
	}{
		"several and no choice": {
			fx.Options(bucket, share), "", filesystem.ErrChoiceRequired,
			"filesystem.uploads.driver is unset, and more than one driver is declared; declared: bucket, share",
		},
		"one that isn't listed": {
			bucket, "memory", filesystem.ErrUndeclared,
			`filesystem.uploads.driver "memory" names no declared driver; declared: bucket`,
		},
		"a mistyped one": {
			fx.Options(bucket, share), "shaer", filesystem.ErrUndeclared,
			`filesystem.uploads.driver "shaer" names no declared driver; declared: bucket, share`,
		},
		"none listed": {
			fx.Options(), "bucket", filesystem.ErrNothingDeclared,
			"no driver is declared for filesystem.uploads.driver",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Nothing asks for the disk, or even for the Disks.
			err := appErr(filesystem.Module, tc.drivers, filesystem.ProvideDisk("uploads"),
				provideConfig(filesystem.Config[noSections]{"uploads": {Driver: tc.driver}}))

			require.ErrorIs(t, err, tc.err)
			assert.ErrorContains(t, err, tc.message)
		})
	}
}

func TestModuleEveryDisksDriverIsReported(t *testing.T) {
	t.Parallel()

	err := appErr(filesystem.Module, provideNamed(t, "bucket"),
		filesystem.ProvideDisk("b"), filesystem.ProvideDisk("a"), filesystem.ProvideDisk("c"),
		provideConfig(filesystem.Config[noSections]{"b": {Driver: "x"}, "a": {Driver: "y"}}))

	assert.ErrorContains(t, err, `filesystem.a.driver "y" names no declared driver; declared: bucket`+"\n"+
		`undeclared name: filesystem: filesystem.b.driver "x" names no declared driver; declared: bucket`)
}

func TestModuleTheOnlyDriverNeedsNoChoiceOrEntry(t *testing.T) {
	t.Parallel()

	j := &journal{}

	var disk *filesystem.FS

	startApp(t, filesystem.Module,
		provideDrivers("bucket", map[string]*MockDriver{"uploads": mockDriver(t, j, "uploads", nil)}),
		filesystem.ProvideDisk("uploads"), useDisk(&disk, "uploads"))

	assert.Equal(t, []string{"open uploads"}, j.all())
}

func TestModuleWithNoDisksStarts(t *testing.T) {
	t.Parallel()

	startApp(t, filesystem.Module)
	startApp(t, filesystem.Module, provideNamed(t, "bucket"), provideConfig(filesystem.Config[noSections]{}))
}

func TestModuleSectionForNoRegisteredDriverFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(filesystem.Module, provideNamed(t, "share"), filesystem.ProvideDisk("uploads"),
		provideConfig(filesystem.Config[bucketSections]{}))

	require.ErrorIs(t, err, filesystem.ErrUndeclared)
	assert.ErrorContains(t, err,
		"filesystem: driver section bucket, field Bucket, names no registered driver; registered: share")
}

func TestModuleSectionOfAnotherTypeFailsStartup(t *testing.T) {
	t.Parallel()

	type wrong struct {
		Bucket noSections `mapstructure:"bucket" validate:"-"`
	}

	err := appErr(filesystem.Module, provideBucket(), filesystem.ProvideDisk("uploads"),
		provideConfig(filesystem.Config[wrong]{}))

	require.ErrorIs(t, err, filesystem.ErrInvalidBuild)
	assert.ErrorContains(t, err, "filesystem: driver section bucket, field Bucket, is filesystem_test.noSections, but "+
		"driver bucket takes filesystem_test.bucketSection")
}

func TestModuleDriverWithNoSectionGetsAZeroOne(t *testing.T) {
	t.Parallel()

	var (
		section *bucketSection
		disk    *filesystem.FS
	)

	startApp(t, filesystem.Module,
		filesystem.ProvideDriver("bucket", func() func(string, bucketSection) filesystem.Driver {
			return func(name string, s bucketSection) filesystem.Driver {
				section = &s

				return mockDriver(t, &journal{}, name, nil)
			}
		}),
		filesystem.ProvideDisk("uploads"), useDisk(&disk, "uploads"))

	assert.Equal(t, &bucketSection{}, section)
}

func TestModuleConfigWhoseInputIsMissingFailsStartup(t *testing.T) {
	t.Parallel()

	type appConfig struct{ Disks filesystem.Config[noSections] }

	err := appErr(filesystem.Module, provideNamed(t, "bucket"), filesystem.ProvideDisk("uploads"),
		filesystem.ProvideConfig(func(c appConfig) filesystem.Config[noSections] { return c.Disks }))

	require.Error(t, err)
	assert.ErrorContains(t, err, "missing type: filesystem_test.appConfig")
}
