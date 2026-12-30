package configloader_test

import (
	"encoding/base64"
	"errors"
	"log/slog"
	"math"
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

// integers is a config with a field of each kind of integer a number in a file can be too large, too small or not whole
// for.
type integers struct {
	Port    uint16        `mapstructure:"port"`
	Budget  uint64        `mapstructure:"budget"`
	Workers int           `mapstructure:"workers"`
	Offset  int8          `mapstructure:"offset"`
	Timeout time.Duration `mapstructure:"timeout"`
	Level   slog.Level    `mapstructure:"level"`
	Retries *uint8        `mapstructure:"retries"`
	Ports   []uint16      `mapstructure:"ports"`
}

func TestNumberItsFieldCantHoldFails(t *testing.T) {
	for _, tt := range []struct{ file, contents, key, typ, value string }{
		{"config.yaml", "port: 70000", "port", "uint16", "70000"},
		{"config.toml", "port = 70000", "port", "uint16", "70000"},
		{"config.json", `{"port": 70000}`, "port", "uint16", "70000"},
		{"config.yaml", "port: -1", "port", "uint16", "-1"},
		{"config.yaml", "budget: -1", "budget", "uint64", "-1"},
		{"config.json", `{"budget": -1}`, "budget", "uint64", "-1"},
		{"config.yaml", "budget: 1e30", "budget", "uint64", "e+30"},
		{"config.yaml", "workers: 2.5", "workers", "int", "2.5"},
		{"config.json", `{"workers": 2.5}`, "workers", "int", "2.5"},
		{"config.yaml", "workers: 9223372036854775808", "workers", "int", "9223372036854775808"},
		{"config.json", `{"workers": 9223372036854775808}`, "workers", "int", "9.22"},
		{"config.yaml", "workers: .inf", "workers", "int", "Inf"},
		{"config.yaml", "workers: .nan", "workers", "int", "NaN"},
		{"config.yaml", "offset: 300", "offset", "int8", "300"},
		{"config.yaml", "offset: -129", "offset", "int8", "-129"},
		{"config.yaml", "timeout: 1.5", "timeout", "time.Duration", "1.5"},
		{"config.yaml", "level: 0.5", "level", "slog.Level", "0.5"},
		{"config.yaml", "retries: 256", "retries", "uint8", "256"},
		{"config.yaml", "ports: [80, 70000]", "ports[1]", "uint16", "70000"},
	} {
		t.Run(tt.file+" "+tt.contents, func(t *testing.T) {
			isolate(t)

			cfg, err := configloader.Load(configloader.Options[integers]{
				Name:     name,
				Filename: writeFile(t, t.TempDir(), tt.file, tt.contents+"\n"),
			})
			require.ErrorIs(t, err, configloader.ErrUndecodableValue, "loaded %+v", cfg)
			require.ErrorContains(t, err, "'"+tt.key+"'")
			require.ErrorContains(t, err, tt.typ)
			assert.NotContains(t, err.Error(), tt.value)
		})
	}
}

func TestNumberItsFieldCanHoldLoads(t *testing.T) {
	want := integers{
		Port: math.MaxUint16, Budget: 1 << 53, Workers: -3, Offset: math.MinInt8, Timeout: time.Second,
		Level: slog.LevelWarn, Retries: new(uint8(math.MaxUint8)), Ports: []uint16{0, 80},
	}

	for file, contents := range map[string]string{
		"config.yaml": "port: 65535\nbudget: 9007199254740992\nworkers: -3.0\noffset: -128\ntimeout: 1000000000\n" +
			"level: 4\nretries: 255\nports: [0, 80]\n",
		"config.json": `{"port": 65535, "budget": 9007199254740992, "workers": -3, "offset": -128,
			"timeout": 1000000000, "level": 4, "retries": 255, "ports": [0, 80]}`,
	} {
		t.Run(file, func(t *testing.T) {
			isolate(t)

			cfg, err := configloader.Load(configloader.Options[integers]{
				Name:     name,
				Filename: writeFile(t, t.TempDir(), file, contents),
			})
			require.NoError(t, err)
			assert.Equal(t, want, cfg)
		})
	}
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

// mode is a string enum that refuses any other text, an empty one included.
type mode string

func (m *mode) UnmarshalText(text []byte) error {
	switch v := mode(text); v {
	case "fast", "safe":
		*m = v

		return nil
	default:
		return errors.New("unknown mode")
	}
}

func TestStringThatChecksItsText(t *testing.T) {
	type config struct {
		Mode mode `mapstructure:"mode"`
	}

	for _, tt := range []struct {
		name, env   string
		def, want   mode
		undecodable bool
	}{
		{name: "unset"},
		{name: "a default", def: "safe", want: "safe"},
		{name: "a value", env: "fast", def: "safe", want: "fast"},
		{name: "a value it refuses", env: "slow", def: "safe", undecodable: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolate(t)

			if tt.env != "" {
				t.Setenv("MY_SVC_MODE", tt.env)
			}

			cfg, err := configloader.Load(configloader.Options[config]{Name: name, Defaults: config{Mode: tt.def}})

			if tt.undecodable {
				require.ErrorIs(t, err, configloader.ErrUndecodableValue)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, cfg.Mode)
		})
	}
}

// encoded is a string set from its base64 text, so decoding a value twice changes it.
type encoded string

func (e *encoded) UnmarshalText(text []byte) error {
	b, err := base64.StdEncoding.DecodeString(string(text))
	*e = encoded(b)

	return err
}

func TestDefaultIsntDecodedFromTextAgain(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_FROM_ENV", base64.StdEncoding.EncodeToString([]byte("password")))

	type config struct {
		Key     encoded            `mapstructure:"key"`
		Pointer *encoded           `mapstructure:"pointer"`
		List    []encoded          `mapstructure:"list"`
		Named   map[string]encoded `mapstructure:"named"`
		FromEnv encoded            `mapstructure:"from_env"`
	}

	// Each default is valid base64 too, so decoding it again succeeds and gives other bytes.
	want := config{
		Key:     "password",
		Pointer: new(encoded("password")),
		List:    []encoded{"password"},
		Named:   map[string]encoded{"a": "password"},
	}

	cfg, err := configloader.Load(configloader.Options[config]{Name: name, Defaults: want})
	require.NoError(t, err)

	want.FromEnv = "password"
	assert.Equal(t, want, cfg)
}
