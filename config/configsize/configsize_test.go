package configsize_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/config/configvalidator"
)

type config struct {
	Limit configsize.Bytes `mapstructure:"limit"`
}

type boundedConfig struct {
	Limit configsize.Bytes `mapstructure:"limit" validate:"lte=1048576"`
}

func TestUnmarshalTextDecodesSIAndIECUnits(t *testing.T) {
	t.Parallel()

	tests := []struct {
		text string
		want configsize.Bytes
	}{
		{text: "64MiB", want: 67108864},
		{text: "64MB", want: 64000000},
		{text: "64Mi", want: 67108864},
		{text: "64 mib", want: 67108864},
		{text: "64M", want: 64000000},
		{text: "1048576", want: 1048576},
		{text: "7EiB", want: 7 << 60},
	}

	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			t.Parallel()

			var b configsize.Bytes

			require.NoError(t, b.UnmarshalText([]byte(tt.text)))
			assert.Equal(t, tt.want, b)
		})
	}
}

func TestUnitConstantsMatchTheirText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		text string
		want configsize.Bytes
	}{
		{text: "1KB", want: configsize.KB},
		{text: "1MB", want: configsize.MB},
		{text: "1GB", want: configsize.GB},
		{text: "1TB", want: configsize.TB},
		{text: "1KiB", want: configsize.KiB},
		{text: "1MiB", want: configsize.MiB},
		{text: "1GiB", want: configsize.GiB},
		{text: "1TiB", want: configsize.TiB},
	}

	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			t.Parallel()

			var b configsize.Bytes

			require.NoError(t, b.UnmarshalText([]byte(tt.text)))
			assert.Equal(t, tt.want, b)
		})
	}
}

func TestUnmarshalTextRoundsFractionsDown(t *testing.T) {
	t.Parallel()

	tests := []struct {
		text string
		want configsize.Bytes
	}{
		{text: "1.5KiB", want: 1536},
		{text: "2.9", want: 2},
		{text: "1.005KB", want: 1005},
		{text: "1.001GB", want: 1001000000},
		{text: "7.9999999999999999EiB", want: 9223372036854775692},
	}

	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			t.Parallel()

			var b configsize.Bytes

			require.NoError(t, b.UnmarshalText([]byte(tt.text)))
			assert.Equal(t, tt.want, b)
		})
	}
}

func TestUnmarshalTextRejectsTextThatIsNotASize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		text string
	}{
		{name: "empty", text: ""},
		{name: "unknown unit", text: "16 megabytes"},
		{name: "no number", text: "MiB"},
		{name: "leading space", text: " 1MiB"},
		{name: "decimal comma", text: "1,5GiB"},
		{name: "thousands separator", text: "1,024"},
		{name: "minus sign", text: "-1MiB"},
		{name: "plus sign", text: "+1MiB"},
		{name: "past the largest int64", text: "8EiB"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			b := configsize.Bytes(7)

			err := b.UnmarshalText([]byte(tt.text))
			require.ErrorIs(t, err, configsize.ErrInvalidSize)
			require.ErrorContains(t, err, strconv.Quote(tt.text))
			assert.Equal(t, configsize.Bytes(7), b)
		})
	}
}

func TestSizesLoadThroughConfigloader(t *testing.T) {
	t.Run("a number in a file", func(t *testing.T) {
		cfg, err := load[config](t, "limit: 1048576\n")
		require.NoError(t, err)
		assert.Equal(t, configsize.Bytes(1048576), cfg.Limit)
	})

	t.Run("text in a file", func(t *testing.T) {
		cfg, err := load[config](t, "limit: 2MiB\n")
		require.NoError(t, err)
		assert.Equal(t, configsize.Bytes(2097152), cfg.Limit)
	})

	t.Run("text from the environment", func(t *testing.T) {
		t.Setenv("CONFIGSIZE_LIMIT", "2MB")

		cfg, err := load[config](t, "")
		require.NoError(t, err)
		assert.Equal(t, configsize.Bytes(2000000), cfg.Limit)
	})

	t.Run("text that isn't a size", func(t *testing.T) {
		t.Setenv("CONFIGSIZE_LIMIT", "lots")

		_, err := load[config](t, "")
		require.ErrorIs(t, err, configloader.ErrUndecodableValue)
		assert.NotContains(t, err.Error(), "lots")
	})
}

func TestValidationChecksASizeAsBytes(t *testing.T) {
	t.Parallel()

	_, err := load[boundedConfig](t, "limit: 2MiB\n")

	violation, ok := errors.AsType[*configvalidator.Error](err)
	require.True(t, ok, "not a *configvalidator.Error: %v", err)
	assert.Equal(t, "limit", violation.Key)
	assert.Equal(t, &configvalidator.RuleError{Tag: "lte", Param: "1048576"}, violation.Err)

	cfg, err := load[boundedConfig](t, "limit: 1MiB\n")
	require.NoError(t, err)
	assert.Equal(t, configsize.MiB, cfg.Limit)
}

// load writes contents as a YAML config file and loads a T from it and the environment under the name configsize.
func load[T any](t *testing.T, contents string) (T, error) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))

	return configloader.Load(configloader.Options[T]{Name: "configsize", Filename: path})
}
