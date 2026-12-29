package configloader_test

import (
	"errors"
	"log/slog"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
)

func TestNameIsChecked(t *testing.T) {
	for _, n := range []string{"", "../etc", "my svc", "my.svc", "1password-sync"} {
		t.Run(n, func(t *testing.T) {
			_, err := configloader.Load(configloader.Options[testConfig]{Name: n})
			require.ErrorIs(t, err, configloader.ErrInvalidName)
		})
	}
}

func TestProvideSearchesWithoutAPath(t *testing.T) {
	isolate(t)

	var cfg testConfig

	dir := t.TempDir()
	writeFile(t, dir, "config.yaml", "http:\n  port: 9090\n")

	app := fxtest.New(t,
		configloader.Provide(configloader.Options[testConfig]{Name: name, SearchPaths: []string{dir}}),
		fx.Populate(&cfg),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, 9090, cfg.HTTP.Port)
}

func TestProvideFailsTheAppWhenTheLoadFails(t *testing.T) {
	isolate(t)

	var cfg testConfig

	app := fx.New(
		fx.NopLogger,
		configloader.Provide(configloader.Options[testConfig]{Name: name}),
		configloader.WithFilename(configFile(t, "htpp:\n  port: 9090\n")),
		fx.Populate(&cfg),
	)

	require.ErrorIs(t, app.Err(), configloader.ErrUnknownKeys)
	require.ErrorIs(t, app.Start(t.Context()), configloader.ErrUnknownKeys)
}

type fannedOut struct {
	fx.Out

	HTTP HTTPConfig `mapstructure:"http"`
	DB   DBConfig   `mapstructure:"db"`
}

func TestProvideFansOutAConfigEmbeddingFxOut(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_DB_HOST", "db")

	var (
		http HTTPConfig
		db   DBConfig
	)

	app := fxtest.New(t,
		configloader.Provide(configloader.Options[fannedOut]{Name: name}),
		configloader.WithFilename(configFile(t, "http:\n  port: 9090\n")),
		fx.Populate(&http, &db),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, HTTPConfig{Port: 9090}, http)
	assert.Equal(t, DBConfig{Host: "db"}, db)
}

func TestProvideReportsThroughTheAppsLogger(t *testing.T) {
	isolate(t)

	var cfg testConfig

	records, logger := newCapture()
	path := configFile(t, "http:\n  port: 9090\n")

	app := fxtest.New(t,
		configloader.Provide(configloader.Options[testConfig]{Name: name, Logger: slog.New(slog.DiscardHandler)}),
		configloader.WithFilename(path),
		fx.Supply(logger),
		fx.Populate(&cfg),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, []record{{
		Level:   slog.LevelInfo,
		Message: "loaded config file",
		Attrs:   map[string]any{"path": path},
	}}, records.all())
}

func TestProvideOptionReusedInAnotherApp(t *testing.T) {
	isolate(t)

	var first, second testConfig

	provide := configloader.Provide(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "http:\n  port: 1111\n"),
	})

	app := fxtest.New(
		t,
		provide,
		configloader.WithFilename(configFile(t, "http:\n  port: 9090\n")),
		fx.Populate(&first),
	)
	app.RequireStart()
	app.RequireStop()

	app = fxtest.New(t, provide, fx.Populate(&second))
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, 9090, first.HTTP.Port)
	assert.Equal(t, 1111, second.HTTP.Port)
}

func TestInvalidValueIsAViolation(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_HTTP_PORT", "80")

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Defaults: testConfig{Hosts: []string{"a"}},
	})
	require.ErrorContains(t, err, "validating config: http.port: fails min=1024")

	violation, ok := errors.AsType[*configvalidator.Error](err)
	require.True(t, ok)
	assert.Equal(t, "http.port", violation.Key)
	assert.Zero(t, cfg)
}

func TestEveryViolationIsReported(t *testing.T) {
	isolate(t)

	type config struct {
		Host string `mapstructure:"host" validate:"required"`
		Port int    `mapstructure:"port" validate:"min=1024"`
	}

	_, err := configloader.Load(configloader.Options[config]{Name: name})

	violations, ok := errors.AsType[configvalidator.Errors](err)
	require.True(t, ok)
	assert.Len(t, violations, 2)
}

type MessagingConfig struct {
	Mode string     `mapstructure:"mode" validate:"oneof=file amqp"`
	AMQP AMQPConfig `mapstructure:"amqp" validate:"-"`
}

type AMQPConfig struct {
	URL string `mapstructure:"url" validate:"required,url"`
}

func TestDormantModeStructLoads(t *testing.T) {
	isolate(t)

	type config struct {
		Messaging MessagingConfig `mapstructure:"messaging"`
	}

	cfg, err := configloader.Load(configloader.Options[config]{
		Name:     name,
		Filename: configFile(t, "messaging:\n  mode: file\n"),
	})
	require.NoError(t, err)
	assert.Equal(t, "file", cfg.Messaging.Mode)
}

func TestIndependentLoads(t *testing.T) {
	isolate(t)

	type other struct {
		Port int `mapstructure:"port"`
	}

	t.Setenv("MY_SVC_HTTP_PORT", "9191")
	t.Setenv("OTHER_PORT", "7070")

	first, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Defaults: testConfig{HTTP: HTTPConfig{Host: "localhost"}},
	})
	require.NoError(t, err)

	second, err := configloader.Load(configloader.Options[other]{Name: "other"})
	require.NoError(t, err)

	again, err := configloader.Load(configloader.Options[testConfig]{Name: name})
	require.NoError(t, err)

	assert.Equal(t, HTTPConfig{Host: "localhost", Port: 9191}, first.HTTP)
	assert.Equal(t, other{Port: 7070}, second)
	assert.Equal(t, HTTPConfig{Port: 9191}, again.HTTP)
}

func TestNoRecordHoldsAValue(t *testing.T) {
	isolate(t)

	records, logger := newCapture()

	t.Setenv("MY_SVC_HTTP_HOST", "planted-env")
	t.Setenv("MY_SVC_DB_PASSWORD", "planted-secret")

	_, err := configloader.Load(configloader.Options[testConfig]{
		Name:             name,
		Filename:         configFile(t, "labels:\n  team: planted-file\nhtpp: planted-unknown\n"),
		AllowUnknownKeys: true,
		Logger:           logger,
	})
	require.NoError(t, err)
	require.NotEmpty(t, records.all())
	assert.NotContains(t, records.rendered(), "planted")
}

func TestFailureIsReturnedNotLogged(t *testing.T) {
	isolate(t)

	records, logger := newCapture()
	path := configFile(t, "http:\n  port: 80\n")

	_, err := configloader.Load(configloader.Options[testConfig]{Name: name, Filename: path, Logger: logger})
	require.ErrorContains(t, err, "http.port: fails min=1024")
	assert.Equal(t, []record{{
		Level:   slog.LevelInfo,
		Message: "loaded config file",
		Attrs:   map[string]any{"path": path},
	}}, records.all())
}

func TestNoLoggerLoadsTheSame(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_HTTP_PORT", "9191")

	options := configloader.Options[testConfig]{
		Name:             name,
		Filename:         configFile(t, "htpp: 1\nhosts: [a]\n"),
		AllowUnknownKeys: true,
	}

	without, err := configloader.Load(options)
	require.NoError(t, err)

	records, logger := newCapture()
	options.Logger = logger

	with, err := configloader.Load(options)
	require.NoError(t, err)
	require.NotEmpty(t, records.all())
	assert.Equal(t, with, without)
}

// valueConfig has a field of each configvalue type.
type valueConfig struct {
	DB struct {
		Password configvalue.String `mapstructure:"password"`
	} `mapstructure:"db"`

	Trusted configvalue.Value[netip.Prefix] `mapstructure:"trusted"`

	TLS struct {
		CertFile configvalue.File[[]byte] `mapstructure:"cert_file"`
	} `mapstructure:"tls"`
}

func TestValueFileURIs(t *testing.T) {
	for _, tc := range []struct{ name, text, path string }{
		{"full form", "file:///run/secrets/db", "/run/secrets/db"},
		{"minimal form", "file:/run/secrets/db", "/run/secrets/db"},
		{"localhost", "file://localhost/run/secrets/db", "/run/secrets/db"},
		{"percent-encoding", "file:///run/my%20secrets/db", "/run/my secrets/db"},
	} {
		t.Run(tc.name+" from the environment", func(t *testing.T) {
			isolate(t)
			t.Setenv("MY_SVC_DB_PASSWORD", tc.text)

			cfg, err := configloader.Load(configloader.Options[valueConfig]{Name: name})
			require.NoError(t, err)

			path, ok := cfg.DB.Password.Path()

			assert.True(t, ok)
			assert.Equal(t, tc.path, path)
		})

		t.Run(tc.name+" from the config file", func(t *testing.T) {
			isolate(t)

			cfg, err := configloader.Load(configloader.Options[valueConfig]{
				Name:     name,
				Filename: configFile(t, "db:\n  password: \""+tc.text+"\"\n"),
			})
			require.NoError(t, err)

			path, ok := cfg.DB.Password.Path()

			assert.True(t, ok)
			assert.Equal(t, tc.path, path)
		})
	}
}

func TestValueBadFileURIFailsNamingTheKey(t *testing.T) {
	for _, text := range []string{"file://etc/secret", "file:secrets/db", "file:///run/secrets/db?watch=1"} {
		t.Run(text, func(t *testing.T) {
			isolate(t)
			t.Setenv("MY_SVC_DB_PASSWORD", text)

			_, err := configloader.Load(configloader.Options[valueConfig]{Name: name})
			require.Error(t, err)
			require.ErrorContains(t, err, "db.password")
			assert.NotContains(t, err.Error(), text)
		})
	}
}

func TestValueLiterals(t *testing.T) {
	for _, text := range []string{"hunter2", "https://example.com/token"} {
		t.Run(text, func(t *testing.T) {
			isolate(t)
			t.Setenv("MY_SVC_DB_PASSWORD", text)

			cfg, err := configloader.Load(configloader.Options[valueConfig]{Name: name})
			require.NoError(t, err)

			_, ok := cfg.DB.Password.Path()

			assert.False(t, ok)

			r, err := cfg.DB.Password.Open(configvalue.Options[string]{})
			require.NoError(t, err)
			assert.Equal(t, text, r.Get(t.Context()))
		})
	}
}

func TestValueEmptyTextInTheConfigFileIsUnset(t *testing.T) {
	isolate(t)

	var defaults valueConfig

	defaults.DB.Password = configvalue.Literal("from-defaults")

	cfg, err := configloader.Load(configloader.Options[valueConfig]{
		Name:     name,
		Defaults: defaults,
		Filename: configFile(t, "db:\n  password: \"\"\n"),
	})
	require.NoError(t, err)
	assert.False(t, cfg.DB.Password.IsSet())
}

func TestValueDefaultFromLiteral(t *testing.T) {
	isolate(t)

	var defaults valueConfig

	defaults.DB.Password = configvalue.Literal("from-defaults")

	cfg, err := configloader.Load(configloader.Options[valueConfig]{Name: name, Defaults: defaults})
	require.NoError(t, err)

	r, err := cfg.DB.Password.Open(configvalue.Options[string]{})
	require.NoError(t, err)
	assert.Equal(t, "from-defaults", r.Get(t.Context()))
}

func TestFileFieldTextIsAPath(t *testing.T) {
	for _, text := range []string{"/etc/tls/tls.crt", "file:///etc/tls/tls.crt"} {
		t.Run(text, func(t *testing.T) {
			isolate(t)
			t.Setenv("MY_SVC_TLS_CERT_FILE", text)

			cfg, err := configloader.Load(configloader.Options[valueConfig]{Name: name})
			require.NoError(t, err)
			assert.Equal(t, text, cfg.TLS.CertFile.Path())
		})
	}
}

func TestValueTextDecodedLiteral(t *testing.T) {
	isolate(t)

	cfg, err := configloader.Load(configloader.Options[valueConfig]{
		Name:     name,
		Filename: configFile(t, "trusted: 10.0.0.0/8\n"),
	})
	require.NoError(t, err)

	r, err := cfg.Trusted.Open(configvalue.Options[netip.Prefix]{})
	require.NoError(t, err)
	assert.Equal(t, netip.MustParsePrefix("10.0.0.0/8"), r.Get(t.Context()))
}

func TestValueBadLiteralNamesTheKeyAndTypeButNotTheLiteral(t *testing.T) {
	isolate(t)

	_, err := configloader.Load(configloader.Options[valueConfig]{
		Name:     name,
		Filename: configFile(t, "trusted: hunter2\n"),
	})
	require.Error(t, err)
	require.ErrorContains(t, err, "trusted")
	require.ErrorContains(t, err, "netip.Prefix")
	assert.NotContains(t, err.Error(), "hunter2")
}

func TestValueOfAnUnsupportedTypeNamesTheKeyAndType(t *testing.T) {
	isolate(t)

	type opaque struct{ A int }

	type config struct {
		Secret configvalue.Value[opaque] `mapstructure:"secret"`
	}

	t.Setenv("MY_SVC_SECRET", "hunter2")

	_, err := configloader.Load(configloader.Options[config]{Name: name})
	require.Error(t, err)
	require.ErrorContains(t, err, "secret")
	require.ErrorContains(t, err, "opaque")
	assert.NotContains(t, err.Error(), "hunter2")
}

func TestLoadingReadsNoValueFiles(t *testing.T) {
	isolate(t)

	records, logger := newCapture()

	cfg, err := configloader.Load(configloader.Options[valueConfig]{
		Name:     name,
		Filename: configFile(t, "db:\n  password: file:///missing\ntls:\n  cert_file: /missing\n"),
		Logger:   logger,
	})
	require.NoError(t, err)
	assert.True(t, cfg.DB.Password.IsSet())
	assert.True(t, cfg.TLS.CertFile.IsSet())
	assert.NotContains(t, records.rendered(), "missing")
}

func TestValueUnsetByEveryLayer(t *testing.T) {
	isolate(t)

	cfg, err := configloader.Load(configloader.Options[valueConfig]{Name: name})
	require.NoError(t, err)
	assert.False(t, cfg.DB.Password.IsSet())
	assert.False(t, cfg.Trusted.IsSet())
	assert.False(t, cfg.TLS.CertFile.IsSet())
}

func TestValueNumbersLoad(t *testing.T) {
	isolate(t)

	type config struct {
		Limit configvalue.Int   `mapstructure:"limit"`
		Ratio configvalue.Float `mapstructure:"ratio"`
		Key   configvalue.Bytes `mapstructure:"key"`
	}

	t.Setenv("MY_SVC_KEY", "abc,def")

	cfg, err := configloader.Load(configloader.Options[config]{
		Name:     name,
		Filename: configFile(t, "limit: 5\nratio: 0.5\n"),
	})
	require.NoError(t, err)

	limit, err := cfg.Limit.Open(configvalue.Options[int]{})
	require.NoError(t, err)
	assert.Equal(t, 5, limit.Get(t.Context()))

	ratio, err := cfg.Ratio.Open(configvalue.Options[float64]{})
	require.NoError(t, err)
	assert.InDelta(t, 0.5, ratio.Get(t.Context()), 0)

	key, err := cfg.Key.Open(configvalue.Options[[]byte]{})
	require.NoError(t, err)
	assert.Equal(t, []byte("abc,def"), key.Get(t.Context()))
}

// The JSON parser gives every number as a float64, whose shortest form has an exponent from a million up.
func TestValueNumbersLoadFromJSON(t *testing.T) {
	isolate(t)

	type config struct {
		Limit    configvalue.Int    `mapstructure:"limit"`
		Offset   configvalue.Int    `mapstructure:"offset"`
		Ratio    configvalue.Float  `mapstructure:"ratio"`
		Password configvalue.String `mapstructure:"password"`
	}

	cfg, err := configloader.Load(configloader.Options[config]{
		Name: name,
		Filename: writeFile(t, t.TempDir(), "config.json",
			`{"limit": 1000000, "offset": -1234567, "ratio": 0.0000005, "password": 12345678}`),
	})
	require.NoError(t, err)

	limit, err := cfg.Limit.Open(configvalue.Options[int]{})
	require.NoError(t, err)
	assert.Equal(t, 1000000, limit.Get(t.Context()))

	offset, err := cfg.Offset.Open(configvalue.Options[int]{})
	require.NoError(t, err)
	assert.Equal(t, -1234567, offset.Get(t.Context()))

	ratio, err := cfg.Ratio.Open(configvalue.Options[float64]{})
	require.NoError(t, err)
	assert.InDelta(t, 0.0000005, ratio.Get(t.Context()), 0)

	password, err := cfg.Password.Open(configvalue.Options[string]{})
	require.NoError(t, err)
	assert.Equal(t, "12345678", password.Get(t.Context()), "a number for a string keeps its digits")
}

func TestValueNumberFromTheEnvironment(t *testing.T) {
	isolate(t)

	type config struct {
		Limit configvalue.Int `mapstructure:"limit"`
	}

	t.Setenv("MY_SVC_LIMIT", "hunter2")

	_, err := configloader.Load(configloader.Options[config]{Name: name})
	require.Error(t, err)
	require.ErrorContains(t, err, "limit")
	assert.NotContains(t, err.Error(), "hunter2")
}
