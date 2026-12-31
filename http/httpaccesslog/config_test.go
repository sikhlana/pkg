package httpaccesslog_test

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpaccesslog"
)

func TestMinStatusIsZeroOrAStatus(t *testing.T) {
	t.Parallel()

	tests := map[int]bool{
		-1:  false,
		0:   true,
		1:   false,
		5:   false,
		99:  false,
		100: true,
		500: true,
		599: true,
		600: false,
	}

	for status, valid := range tests {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			t.Parallel()

			err := configvalidator.Validate(&httpaccesslog.Config{MinStatus: status})

			if valid {
				require.NoError(t, err)

				return
			}

			assertKey(t, "min_status", err)
		})
	}
}

// app is an app's config with an access log's section in it.
type app struct {
	AccessLog httpaccesslog.Config `mapstructure:"access_log"`
}

// load loads an app's config from a TOML file holding content, and the environment.
func load(t *testing.T, content string) (httpaccesslog.Config, error) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

	cfg, err := configloader.Load(configloader.Options[app]{Name: "accesslogtest", Filename: path})

	return cfg.AccessLog, err
}

func TestLevelIsInfoWhenUnset(t *testing.T) {
	t.Parallel()

	cfg, err := load(t, "[access_log]\nmin_status = 500\n")
	require.NoError(t, err)
	assert.Equal(t, httpaccesslog.Config{MinStatus: 500, Level: slog.LevelInfo}, cfg)
}

func TestLevelLoadsFromAFile(t *testing.T) {
	t.Parallel()

	levels := map[string]slog.Level{
		"debug": slog.LevelDebug,
		"info":  slog.LevelInfo,
		"warn":  slog.LevelWarn,
		"error": slog.LevelError,
	}

	for name, level := range levels {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg, err := load(t, "[access_log]\nlevel = \""+name+"\"\n")
			require.NoError(t, err)
			assert.Equal(t, level, cfg.Level)
		})
	}
}

func TestLevelLoadsFromTheEnvironment(t *testing.T) {
	t.Setenv("ACCESSLOGTEST_ACCESS_LOG_LEVEL", "debug")

	cfg, err := load(t, "")
	require.NoError(t, err)
	assert.Equal(t, slog.LevelDebug, cfg.Level)
}

// A number and a boolean decode into a level too, so level = 500, meant for min_status, would log above Error.
func TestAnythingButANamedLevelFailsLoading(t *testing.T) {
	t.Parallel()

	for _, level := range []string{`"loud"`, `500`, `-100`, `true`, `"info+2"`} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()

			_, err := load(t, "[access_log]\nlevel = "+level+"\n")
			require.ErrorContains(t, err, "access_log.level")
		})
	}
}

// assertKey asserts err holds one violation, of key.
func assertKey(t *testing.T, key string, err error) {
	t.Helper()

	violations, ok := errors.AsType[configvalidator.Errors](err)

	if !assert.True(t, ok, "not a configvalidator.Errors: %v", err) || !assert.Len(t, violations, 1) {
		return
	}

	violation, ok := errors.AsType[*configvalidator.Error](violations[0])

	if assert.True(t, ok) {
		assert.Equal(t, key, violation.Key)
	}
}
