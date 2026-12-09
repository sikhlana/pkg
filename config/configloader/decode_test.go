package configloader_test

import (
	"log/slog"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configloader"
)

func TestDurationDecodes(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_HTTP_READ_TIMEOUT", "30s")

	cfg, err := configloader.Load(configloader.Options[testConfig]{Name: name})
	require.NoError(t, err)
	assert.Equal(t, 30*time.Second, cfg.HTTP.ReadTimeout)
}

func TestCommaSeparatedSliceDecodes(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_HOSTS", "a,b")

	cfg, err := configloader.Load(configloader.Options[testConfig]{Name: name})
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, cfg.Hosts)
}

func TestTextDecodedTypesDecodeFromTheFile(t *testing.T) {
	isolate(t)

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "log:\n  level: debug\ntrusted: 10.0.0.0/8\n"),
	})
	require.NoError(t, err)
	assert.Equal(t, slog.LevelDebug, cfg.Log.Level)
	assert.Equal(t, netip.MustParsePrefix("10.0.0.0/8"), cfg.Trusted)
}

func TestNetIPDecodesFromTheEnvironment(t *testing.T) {
	isolate(t)

	type config struct {
		IP net.IP `mapstructure:"ip"`
	}

	t.Setenv("MY_SVC_IP", "10.0.0.1")

	cfg, err := configloader.Load(configloader.Options[config]{Name: name})
	require.NoError(t, err)
	assert.Equal(t, net.ParseIP("10.0.0.1"), cfg.IP)
}

func TestBadNumberNamesTheKeyAndTypeButNotTheValue(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_HTTP_PORT", "hunter2")

	cfg, err := configloader.Load(configloader.Options[testConfig]{Name: name})
	require.ErrorIs(t, err, configloader.ErrUndecodableValue)
	require.ErrorContains(t, err, "decoding config")
	require.ErrorContains(t, err, "http.port")
	require.ErrorContains(t, err, "int")
	assert.NotContains(t, err.Error(), "hunter2")
	assert.Zero(t, cfg)
}

func TestBadTextDecodedValueNamesTheKeyButNotTheValue(t *testing.T) {
	isolate(t)

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "trusted: hunter2\nhttp:\n  port: 9090\n"),
	})
	require.ErrorIs(t, err, configloader.ErrUndecodableValue)
	require.ErrorContains(t, err, "trusted")
	require.ErrorContains(t, err, "netip.Prefix")
	assert.NotContains(t, err.Error(), "hunter2")
	assert.Zero(t, cfg)
}

func TestBadDurationDoesntLeakTheValue(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_HTTP_READ_TIMEOUT", "hunter two")

	_, err := configloader.Load(configloader.Options[testConfig]{Name: name})
	require.ErrorIs(t, err, configloader.ErrUndecodableValue)
	require.ErrorContains(t, err, "http.read_timeout")
	require.ErrorContains(t, err, "time.Duration")
	assert.NotContains(t, err.Error(), "hunter")
}

func TestBadBoolNamesTheKeyButNotTheValue(t *testing.T) {
	isolate(t)

	type config struct {
		Debug bool `mapstructure:"debug"`
	}

	t.Setenv("MY_SVC_DEBUG", "hunter2")

	_, err := configloader.Load(configloader.Options[config]{Name: name})
	require.ErrorIs(t, err, configloader.ErrUndecodableValue)
	require.ErrorContains(t, err, "debug")
	assert.NotContains(t, err.Error(), "hunter2")
}

func TestMismatchedTypeNamesTheKeyButNotTheValue(t *testing.T) {
	isolate(t)

	_, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "http:\n  port: [hunter2, x]\n"),
	})
	require.ErrorIs(t, err, configloader.ErrUndecodableValue)
	require.ErrorContains(t, err, "http.port")
	assert.NotContains(t, err.Error(), "hunter2")
}

func TestScalarForASectionNamesTheKeyButNotTheValue(t *testing.T) {
	isolate(t)

	_, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "http: hunter2\n"),
	})
	require.ErrorIs(t, err, configloader.ErrUndecodableValue)
	require.ErrorContains(t, err, "http")
	assert.NotContains(t, err.Error(), "hunter2")
}

func TestMapForAnArrayNamesTheKeyButNotTheValue(t *testing.T) {
	isolate(t)

	type config struct {
		Pair [2]string `mapstructure:"pair"`
	}

	// Allowing unknown keys lets the map's entry past the key check, so decoding meets the map itself.
	_, err := configloader.Load(configloader.Options[config]{
		Name:             name,
		Filename:         configFile(t, "pair:\n  a: hunter2\n"),
		AllowUnknownKeys: true,
	})
	require.ErrorIs(t, err, configloader.ErrUndecodableValue)
	require.ErrorContains(t, err, "pair")
	assert.NotContains(t, err.Error(), "hunter2")
}

func TestByteSliceLoadsFromAString(t *testing.T) {
	isolate(t)

	type config struct {
		Key []byte `mapstructure:"key"`
	}

	t.Setenv("MY_SVC_KEY", "abc,def")

	cfg, err := configloader.Load(configloader.Options[config]{Name: name})
	require.NoError(t, err)
	assert.Equal(t, []byte("abc,def"), cfg.Key)
}

func TestCommaSeparatedSliceIsTrimmed(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_HOSTS", "a.example.com, b.example.com ,c.example.com")

	cfg, err := configloader.Load(configloader.Options[testConfig]{Name: name})
	require.NoError(t, err)
	assert.Equal(t, []string{"a.example.com", "b.example.com", "c.example.com"}, cfg.Hosts)
}

func TestNumberForANumericTextDecodedType(t *testing.T) {
	isolate(t)

	type config struct {
		Log struct {
			Level slog.Level `mapstructure:"level"`
		} `mapstructure:"log"`
	}

	cfg, err := configloader.Load(configloader.Options[config]{
		Name:     name,
		Filename: configFile(t, "log:\n  level: 4\n"),
	})
	require.NoError(t, err)
	assert.Equal(t, slog.LevelWarn, cfg.Log.Level)
}
