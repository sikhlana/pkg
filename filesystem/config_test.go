package filesystem_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/filesystem"
)

func TestConfigConstructorOfAnotherShapeFailsStartup(t *testing.T) {
	t.Parallel()

	for name, constructor := range map[string]any{
		"nil":                           nil,
		"not a func":                    filesystem.Config[noSections]{},
		"returns nothing":               func() {},
		"a map, not a Config":           func() map[string]filesystem.DiskConfig[noSections] { return nil },
		"a pointer to a Config":         func() *filesystem.Config[noSections] { return nil },
		"a Config and another":          func() (filesystem.Config[noSections], int) { return nil, 0 },
		"a Config and two more":         func() (filesystem.Config[noSections], int, error) { return nil, 0, nil },
		"sections that aren't a struct": func() filesystem.Config[int] { return nil },
	} {
		err := appErr(filesystem.ProvideConfig(constructor))

		require.ErrorIs(t, err, filesystem.ErrInvalidBuild, name)
		require.ErrorContains(t, err, "filesystem: config constructor", name)

		if ct := reflect.TypeOf(constructor); ct != nil && ct.Kind() == reflect.Func && ct.NumOut() > 0 {
			assert.ErrorContains(t, err, ct.Out(0).String(), name)
		}
	}
}

func TestConfigConstructorsOfEveryRightShape(t *testing.T) {
	t.Parallel()

	for name, constructor := range map[string]any{
		"a Config": func() filesystem.Config[noSections] { return nil },
		"a Config and an error": func() (filesystem.Config[bucketSections], error) {
			return filesystem.Config[bucketSections]{}, nil
		},
	} {
		require.NoError(t, appErr(filesystem.ProvideConfig(constructor)), name)
	}
}

func TestConfigWhoseInputIsMissingFailsStartup(t *testing.T) {
	t.Parallel()

	type appConfig struct{ Disks filesystem.Config[noSections] }

	// The Config is optional to Module, and fx takes an optional input whose constructor can't be called for one that
	// was never given, which would leave every disk's entry empty and no word of it.
	err := appErr(filesystem.ProvideConfig(func(c appConfig) filesystem.Config[noSections] { return c.Disks }))

	require.Error(t, err)
	assert.ErrorContains(t, err, "missing type: filesystem_test.appConfig")
}

func TestConfigGivenTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	require.Error(t, appErr(
		provideConfig(filesystem.Config[noSections]{}), provideConfig(filesystem.Config[noSections]{}),
	))
}

func TestConfigConstructorTakesItsAnnotatedInputs(t *testing.T) {
	t.Parallel()

	var asked string

	require.NoError(t, appErr(
		fx.Supply(fx.Annotate("uploads", fx.ResultTags(`name:"disk"`))),
		filesystem.ProvideConfig(func(name string) filesystem.Config[noSections] {
			asked = name

			return nil
		}, fx.ParamTags(`name:"disk"`)),
	))
	assert.Equal(t, "uploads", asked)
}

func TestConfigLoadedFromAFile(t *testing.T) {
	type appConfig struct {
		Filesystem filesystem.Config[bucketSections] `mapstructure:"filesystem"`
	}

	t.Setenv("APP_FILESYSTEM_ARCHIVE_BUCKET_PREFIX", "years")

	// The archive's local section has no root, and its bucket section is the one in use: neither is checked as the
	// config loads.
	cfg, err := configloader.Load(configloader.Options[appConfig]{Name: "app", Filename: configFile(t, `
filesystem:
  uploads:
    driver: local
    local: {root: /var/lib/app/uploads}
  archive:
    driver: bucket
    local: {}
    bucket: {}
  scratch:
`)})
	require.NoError(t, err)

	assert.Equal(t, filesystem.Config[bucketSections]{
		"uploads": {Driver: "local", Local: filesystem.LocalConfig{Root: "/var/lib/app/uploads"}},
		"archive": {Driver: "bucket", Drivers: bucketSections{Bucket: bucketSection{Prefix: "years"}}},
		"scratch": {},
	}, cfg.Filesystem)
}

func TestConfigWithASectionTheAppDoesNotNameFailsToLoad(t *testing.T) {
	t.Parallel()

	type appConfig struct {
		Filesystem filesystem.Config[noSections] `mapstructure:"filesystem"`
	}

	_, err := configloader.Load(configloader.Options[appConfig]{Name: "app", Filename: configFile(t, `
filesystem:
  uploads:
    bucket: {prefix: a}
`)})

	assert.ErrorContains(t, err, "bucket")
}
