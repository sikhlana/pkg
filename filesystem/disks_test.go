package filesystem_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/filesystem"
)

func TestDiskNobodyDeclaredFailsWhateverAsked(t *testing.T) {
	t.Parallel()

	j := &journal{}

	var disk *filesystem.FS

	err := appErr(filesystem.Module,
		provideDrivers("bucket", map[string]*MockDriver{"uploads": mockDriver(t, j, "uploads", nil)}),
		filesystem.ProvideDisk("uploads"),
		useDisk(&disk, "upload"))

	require.ErrorIs(t, err, filesystem.ErrUndeclared)
	require.ErrorContains(t, err, `filesystem: no disk "upload" is declared; declared: uploads`)
	assert.Nil(t, disk)
	assert.Empty(t, j.all())
}

func TestDiskWithAnInvalidName(t *testing.T) {
	t.Parallel()

	disks, err := filesystem.New(filesystem.Params{Lifecycle: fxtest.NewLifecycle(t)})
	require.NoError(t, err)

	_, err = disks.Disk("Uploads")
	require.ErrorIs(t, err, filesystem.ErrInvalidName)
	require.ErrorContains(t, err, `filesystem: "Uploads"`)

	_, err = disks.Disk("uploads")
	require.ErrorIs(t, err, filesystem.ErrUndeclared)
	assert.ErrorContains(t, err, "none declared")
}

func TestByHandWithInvalidNames(t *testing.T) {
	t.Parallel()

	_, err := filesystem.New(filesystem.Params{
		Lifecycle: fxtest.NewLifecycle(t),
		Drivers:   map[string]filesystem.Driver{"": &MockDriver{}, "ok": &MockDriver{}, "a.b": &MockDriver{}},
	})

	require.ErrorIs(t, err, filesystem.ErrInvalidName)
	require.ErrorContains(t, err, `filesystem: ""`)
	require.ErrorContains(t, err, `filesystem: "a.b"`)
	assert.NotContains(t, err.Error(), `"ok"`)
}

func TestTwoServicesShareADisk(t *testing.T) {
	t.Parallel()

	j := &journal{}

	var one, two *filesystem.FS

	app := fxtest.New(t, filesystem.Module,
		provideDrivers("bucket", map[string]*MockDriver{"uploads": mockDriver(t, j, "uploads", nil)}),
		filesystem.ProvideDisk("uploads"),
		useDisk(&one, "uploads"), useDisk(&two, "uploads"))
	app.RequireStart()
	app.RequireStop()

	assert.Same(t, one, two)
	assert.Equal(t, []string{"open uploads", "close uploads"}, j.all())
}

func TestManyAskForOneDiskAtOnce(t *testing.T) {
	t.Parallel()

	var (
		disks *filesystem.Disks
		built journal
	)

	app := fxtest.New(t, filesystem.Module,
		filesystem.ProvideDriver("bucket", func() func(string, noSections) *MockDriver {
			return func(name string, _ noSections) *MockDriver {
				built.add(name)

				return mockDriver(t, &journal{}, name, nil)
			}
		}),
		filesystem.ProvideDisk("uploads"),
		fx.Populate(&disks))

	got := make([]*filesystem.FS, 50)

	var asking sync.WaitGroup

	for i := range got {
		asking.Go(func() {
			disk, err := disks.Disk("uploads")
			assert.NoError(t, err)

			got[i] = disk
		})
	}

	asking.Wait()

	for _, disk := range got {
		assert.Same(t, got[0], disk)
	}

	assert.Equal(t, []string{"uploads"}, built.all(), "its driver is built once")

	app.RequireStart()
	app.RequireStop()
}

func TestDiskNobodyUsesIsNeverBuilt(t *testing.T) {
	t.Parallel()

	j := &journal{}

	var disk *filesystem.FS

	app := fxtest.New(t, filesystem.Module,
		filesystem.ProvideDriver("bucket", func() func(string, noSections) *MockDriver {
			return func(name string, _ noSections) *MockDriver {
				j.add("build " + name)

				return mockDriver(t, j, name, nil)
			}
		}),
		filesystem.ProvideDisk("uploads"), filesystem.ProvideDisk("reports"),
		useDisk(&disk, "uploads"))
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, []string{"build uploads", "open uploads", "close uploads"}, j.all())
}

func TestDisksOpenBeforeTheirUsersAndCloseAfter(t *testing.T) {
	t.Parallel()

	j := &journal{}

	app := fxtest.New(t,
		// The service comes first, since the order an app lists its modules in mustn't matter.
		fx.Invoke(func(p serviceParams) error {
			_, err := p.Disks.Disk("uploads")

			p.Lifecycle.Append(fx.StartStopHook(
				func() { j.add("service starts") },
				func() { j.add("service stops") },
			))

			return err
		}),
		filesystem.Module,
		provideDrivers("bucket", map[string]*MockDriver{"uploads": mockDriver(t, j, "uploads", nil)}),
		filesystem.ProvideDisk("uploads"))
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, []string{"open uploads", "service starts", "service stops", "close uploads"}, j.all())
}

func TestTwoSlowDisksOpenAtOnce(t *testing.T) {
	t.Parallel()

	var waiting sync.WaitGroup

	waiting.Add(2)

	// Each one opens only once the other has begun to, which opening them in turn would never let happen.
	open := func(ctx context.Context) (afero.Fs, error) {
		waiting.Done()

		both := make(chan struct{})

		go func() {
			defer close(both)

			waiting.Wait()
		}()

		select {
		case <-both:
			return afero.NewMemMapFs(), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	j := &journal{}

	var uploads, reports *filesystem.FS

	startApp(t, filesystem.Module,
		provideDrivers("bucket", map[string]*MockDriver{
			"uploads": mockDriver(t, j, "uploads", open),
			"reports": mockDriver(t, j, "reports", open),
		}),
		filesystem.ProvideDisk("uploads"), filesystem.ProvideDisk("reports"),
		useDisk(&uploads, "uploads"), useDisk(&reports, "reports"))

	assert.ElementsMatch(t, []string{"open uploads", "open reports"}, j.all())
}

func TestOneOfTwoDisksCannotOpen(t *testing.T) {
	t.Parallel()

	opened := make(chan struct{})

	j := &journal{}

	var uploads, reports *filesystem.FS

	app := quietApp(filesystem.Module,
		provideDrivers("bucket", map[string]*MockDriver{
			"uploads": mockDriver(t, j, "uploads", func(context.Context) (afero.Fs, error) {
				defer close(opened)

				return afero.NewMemMapFs(), nil
			}),
			"reports": mockDriver(t, j, "reports", func(context.Context) (afero.Fs, error) {
				<-opened

				return nil, errDriver
			}),
		}),
		filesystem.ProvideDisk("uploads"), filesystem.ProvideDisk("reports"),
		useDisk(&uploads, "uploads"), useDisk(&reports, "reports"),
		fx.Invoke(func(lc fx.Lifecycle) { lc.Append(fx.StartHook(func() { j.add("service starts") })) }))
	require.NoError(t, app.Err())

	err := app.Start(t.Context())

	require.ErrorIs(t, err, errDriver)
	require.ErrorContains(t, err, "opening disk reports: no route to the files")
	assert.ElementsMatch(t, []string{"open uploads", "open reports", "close uploads"}, j.all(),
		"the one that opened is closed, the one that failed isn't, and no service starts")
}

func TestADiskThatFailsEndsAnothersAttempt(t *testing.T) {
	t.Parallel()

	slow := make(chan struct{})

	j := &journal{}

	var uploads, reports *filesystem.FS

	app := quietApp(filesystem.Module,
		provideDrivers("bucket", map[string]*MockDriver{
			"uploads": mockDriver(t, j, "uploads", func(ctx context.Context) (afero.Fs, error) {
				close(slow)
				<-ctx.Done()

				return nil, ctx.Err()
			}),
			"reports": mockDriver(t, j, "reports", func(context.Context) (afero.Fs, error) {
				<-slow

				return nil, errDriver
			}),
		}),
		filesystem.ProvideDisk("uploads"), filesystem.ProvideDisk("reports"),
		useDisk(&uploads, "uploads"), useDisk(&reports, "reports"))

	// The slow one waits for a context that only the other's failure ends, so this returns well within its time.
	err := app.Start(t.Context())

	require.ErrorIs(t, err, errDriver)
	require.NotErrorIs(t, err, context.Canceled, "the one that failed first is the one that's named")
	require.ErrorContains(t, err, "opening disk reports")
	assert.ElementsMatch(t, []string{"open uploads", "open reports"}, j.all(), "neither opened, so neither is closed")
}

func TestADiskThatOpensAfterAnotherFailedIsClosed(t *testing.T) {
	t.Parallel()

	j := &journal{}

	var uploads, reports *filesystem.FS

	app := quietApp(filesystem.Module,
		provideDrivers("bucket", map[string]*MockDriver{
			"uploads": mockDriver(t, j, "uploads", func(ctx context.Context) (afero.Fs, error) {
				<-ctx.Done()

				return afero.NewMemMapFs(), nil
			}),
			"reports": mockDriver(t, j, "reports", func(context.Context) (afero.Fs, error) { return nil, errDriver }),
		}),
		filesystem.ProvideDisk("uploads"), filesystem.ProvideDisk("reports"),
		useDisk(&uploads, "uploads"), useDisk(&reports, "reports"))

	require.ErrorIs(t, app.Start(t.Context()), errDriver)
	assert.ElementsMatch(t, []string{"open uploads", "open reports", "close uploads"}, j.all())
}

func TestTheOpeningContextEndsOnceTheDisksAreOpen(t *testing.T) {
	t.Parallel()

	var kept context.Context

	var disk *filesystem.FS

	startApp(t, filesystem.Module,
		provideDrivers("bucket", map[string]*MockDriver{
			"uploads": mockDriver(t, &journal{}, "uploads", func(ctx context.Context) (afero.Fs, error) {
				kept = ctx //nolint:fatcontext // What the test is about: a driver that keeps the context.

				return afero.NewMemMapFs(), nil
			}),
		}),
		filesystem.ProvideDisk("uploads"),
		useDisk(&disk, "uploads"))

	assert.ErrorIs(t, kept.Err(), context.Canceled, "so a driver that keeps it fails at once, whatever started the app")
}

func TestErrorsClosingAreReported(t *testing.T) {
	t.Parallel()

	stuck := func() *MockDriver {
		driver := NewMockDriver(newController(t))

		driver.EXPECT().Open(anyContext).Return(afero.NewMemMapFs(), nil)
		driver.EXPECT().Close(anyContext).Return(errDriver)

		return driver
	}

	var a, b *filesystem.FS

	app := quietApp(filesystem.Module,
		provideDrivers("bucket", map[string]*MockDriver{"a": stuck(), "b": stuck()}),
		filesystem.ProvideDisk("a"), filesystem.ProvideDisk("b"),
		useDisk(&a, "a"), useDisk(&b, "b"))
	require.NoError(t, app.Start(t.Context()))

	err := app.Stop(t.Context())

	require.ErrorIs(t, err, errDriver)
	require.ErrorContains(t, err, "closing disk a: no route to the files")
	assert.ErrorContains(t, err, "closing disk b: no route to the files")
}

func TestDiskAskedForTooLate(t *testing.T) {
	t.Parallel()

	j := &journal{}

	var (
		disks   *filesystem.Disks
		uploads *filesystem.FS
	)

	app := fxtest.New(t, filesystem.Module,
		provideDrivers("bucket", map[string]*MockDriver{
			"uploads": mockDriver(t, j, "uploads", nil),
			"reports": mockDriver(t, j, "reports", nil),
		}),
		filesystem.ProvideDisk("uploads"), filesystem.ProvideDisk("reports"),
		useDisk(&uploads, "uploads"), fx.Populate(&disks))
	app.RequireStart()

	_, err := disks.Disk("reports")
	require.ErrorIs(t, err, filesystem.ErrStarted)
	require.ErrorContains(t, err, `"reports"`)

	same, err := disks.Disk("uploads")
	require.NoError(t, err)
	assert.Same(t, uploads, same)

	app.RequireStop()

	_, err = disks.Disk("reports")
	require.NoError(t, err, "it opens if the app starts again")
	assert.Equal(t, []string{"open uploads", "close uploads"}, j.all())
}

func TestDisksOpenAgain(t *testing.T) {
	t.Parallel()

	j := &journal{}

	var disk *filesystem.FS

	app := quietApp(filesystem.Module,
		provideDrivers("bucket", map[string]*MockDriver{"uploads": mockDriver(t, j, "uploads", nil)}),
		filesystem.ProvideDisk("uploads"), useDisk(&disk, "uploads"))

	for range 2 {
		require.NoError(t, app.Start(t.Context()))
		require.NoError(t, app.Stop(t.Context()))
	}

	assert.Equal(t, []string{"open uploads", "close uploads", "open uploads", "close uploads"}, j.all())
}

func TestDisksThatFailedToOpenCanOpenLater(t *testing.T) {
	t.Parallel()

	j, attempts := &journal{}, 0

	driver := mockDriver(t, j, "uploads", func(context.Context) (afero.Fs, error) {
		attempts++

		if attempts == 1 {
			return nil, errDriver
		}

		return afero.NewMemMapFs(), nil
	})

	lc := fxtest.NewLifecycle(t)

	disks, err := filesystem.New(filesystem.Params{
		Lifecycle: lc,
		Drivers:   map[string]filesystem.Driver{"uploads": driver, "reports": mockDriver(t, j, "reports", nil)},
	})
	require.NoError(t, err)

	_, err = disks.Disk("uploads")
	require.NoError(t, err)

	require.ErrorIs(t, lc.Start(t.Context()), errDriver)
	require.NoError(t, lc.Stop(t.Context()))

	_, err = disks.Disk("reports")
	require.NoError(t, err, "the app isn't running, so a disk can still be asked for")

	lc.RequireStart().RequireStop()
	assert.ElementsMatch(t, []string{"open uploads", "open uploads", "open reports", "close uploads", "close reports"},
		j.all())
}

func TestAProblemWithTheSectionInUseFailsUnderItsKey(t *testing.T) {
	t.Parallel()

	var disk *filesystem.FS

	err := appErr(filesystem.Module, provideBucket(),
		provideFile[bucketSections](t, "filesystem:\n  uploads:\n    driver: bucket\n"),
		filesystem.ProvideDisk("uploads"), useDisk(&disk, "uploads"))

	require.ErrorContains(t, err, "filesystem.uploads.bucket.prefix: fails required")

	rule, ok := errors.AsType[*configvalidator.RuleError](err)
	require.True(t, ok, "the driver's own error still matches")
	assert.Equal(t, "required", rule.Tag)
}

func TestAFactorysOtherErrorsFailUnderTheSectionsKey(t *testing.T) {
	t.Parallel()

	var disk *filesystem.FS

	err := appErr(filesystem.Module,
		filesystem.ProvideDriver("bucket", func() func(string, noSections) (filesystem.Driver, error) {
			return func(string, noSections) (filesystem.Driver, error) { return nil, errDriver }
		}),
		filesystem.ProvideDisk("uploads"), useDisk(&disk, "uploads"))

	require.ErrorIs(t, err, errDriver)
	assert.ErrorContains(t, err, "filesystem.uploads.bucket: no route to the files")
}

func TestAnIncompleteSectionNobodyUsesStarts(t *testing.T) {
	t.Parallel()

	startApp(t, filesystem.Module, provideBucket(),
		provideFile[bucketSections](t, "filesystem:\n  uploads:\n    driver: bucket\n"),
		filesystem.ProvideDisk("uploads"))
}
