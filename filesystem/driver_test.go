package filesystem_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/filesystem"
)

func TestDriverConstructorOfAnotherShapeFailsStartup(t *testing.T) {
	t.Parallel()

	for name, constructor := range map[string]any{
		"nil":                         nil,
		"a driver, not a func":        &MockDriver{},
		"a driver, not a factory":     func() filesystem.Driver { return &MockDriver{} },
		"a factory taking no name":    func() func(noSections) filesystem.Driver { return nil },
		"a factory taking no section": func() func(string) filesystem.Driver { return nil },
		"a factory of something else": func() func(string, noSections) string { return nil },
		"a factory of a driver and another": func() func(string, noSections) (filesystem.Driver, int) {
			return nil
		},
		"a factory and another": func() (func(string, noSections) filesystem.Driver, int) { return nil, 0 },
	} {
		err := appErr(filesystem.ProvideDriver("bucket", constructor))

		require.ErrorIs(t, err, filesystem.ErrInvalidBuild, name)
		require.ErrorContains(t, err, `filesystem: driver "bucket": constructor is`, name)
	}
}

func TestDriverConstructorsOfEveryRightShape(t *testing.T) {
	t.Parallel()

	for name, constructor := range map[string]any{
		"a factory": func() func(string, noSections) filesystem.Driver { return nil },
		"a factory and an error": func() (func(string, noSections) filesystem.Driver, error) {
			return func(string, noSections) filesystem.Driver { return &MockDriver{} }, nil
		},
		"a factory that can fail": func(noSections) func(string, bucketSection) (filesystem.Driver, error) {
			return nil
		},
		"a factory of a type of its own": func() func(string, noSections) *MockDriver { return nil },
	} {
		require.NoError(t, appErr(filesystem.ProvideDriver("bucket", constructor)), name)
	}
}

func TestDriverWithAnInvalidNameFailsStartup(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "Bucket", "my.bucket", "a/b"} {
		err := appErr(filesystem.ProvideDriver(name, func() func(string, noSections) filesystem.Driver { return nil }))

		require.ErrorIs(t, err, filesystem.ErrInvalidName, name)
		assert.ErrorContains(t, err, "filesystem", name)
	}
}

func TestLocalIsOnlyEverOurs(t *testing.T) {
	t.Parallel()

	err := appErr(filesystem.ProvideDriver("local", func() func(string, filesystem.LocalConfig) filesystem.Driver {
		return nil
	}))

	require.ErrorIs(t, err, filesystem.ErrInvalidBuild)
	assert.ErrorContains(t, err, `driver name "local" is reserved`)
}
