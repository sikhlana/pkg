package configloader_test

import (
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configloader"
)

func TestDefaultOnly(t *testing.T) {
	isolate(t)

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Defaults: testConfig{HTTP: HTTPConfig{Port: 8080}},
	})
	require.NoError(t, err)
	assert.Equal(t, 8080, cfg.HTTP.Port)
}

func TestFileOverDefault(t *testing.T) {
	isolate(t)

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "http:\n  port: 9090\n"),
		Defaults: testConfig{HTTP: HTTPConfig{Host: "localhost", Port: 8080}},
	})
	require.NoError(t, err)
	assert.Equal(t, HTTPConfig{Host: "localhost", Port: 9090}, cfg.HTTP)
}

func TestEnvironmentOverFile(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_HTTP_PORT", "9191")

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "http:\n  port: 9090\n"),
	})
	require.NoError(t, err)
	assert.Equal(t, 9191, cfg.HTTP.Port)
}

func TestSliceIsReplaced(t *testing.T) {
	isolate(t)

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "hosts: [x]\n"),
		Defaults: testConfig{Hosts: []string{"a", "b", "c"}},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"x"}, cfg.Hosts)
}

func TestMapEntriesMerge(t *testing.T) {
	isolate(t)

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "labels:\n  tier: gold\n  zone: eu\n"),
		Defaults: testConfig{Labels: map[string]string{"team": "core", "tier": "silver"}},
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"team": "core", "tier": "gold", "zone": "eu"}, cfg.Labels)
}

func TestNilDefaultSectionStaysNil(t *testing.T) {
	isolate(t)

	cfg, err := configloader.Load(configloader.Options[testConfig]{Name: name})
	require.NoError(t, err)
	assert.Nil(t, cfg.Cache)
}

func TestNestedLeafWithNoDefaultOrFileEntry(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_CACHE_TTL", "60s")

	cfg, err := configloader.Load(configloader.Options[testConfig]{Name: name})
	require.NoError(t, err)
	require.NotNil(t, cfg.Cache)
	assert.Equal(t, time.Minute, cfg.Cache.TTL)
}

func TestSquashedLeafBindsAtTheParentsKey(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_BROADCAST_HTTP_HOST", "example.com")

	cfg, err := configloader.Load(configloader.Options[testConfig]{Name: name})
	require.NoError(t, err)
	assert.Equal(t, "example.com", cfg.Broadcast.HTTP.Host)
}

func TestTextDecodedLeavesFromTheEnvironment(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_CUTOFF", "2026-01-02T03:04:05Z")
	t.Setenv("MY_SVC_TRUSTED", "10.0.0.0/8")

	cfg, err := configloader.Load(configloader.Options[testConfig]{Name: name})
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), cfg.Cutoff)
	assert.Equal(t, netip.MustParsePrefix("10.0.0.0/8"), cfg.Trusted)
}

func TestTextDecodedDefaultsSurvive(t *testing.T) {
	isolate(t)

	cutoff := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	trusted := netip.MustParsePrefix("10.0.0.0/8")

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Defaults: testConfig{Cutoff: cutoff, Trusted: trusted},
	})
	require.NoError(t, err)
	assert.Equal(t, cutoff, cfg.Cutoff)
	assert.Equal(t, trusted, cfg.Trusted)
}

func TestMapEntryFromTheFileIsOverridden(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_DATABASES_REPORTING_PASSWORD", "from-env")

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "databases:\n  reporting:\n    host: db\n    password: from-file\n"),
	})
	require.NoError(t, err)
	assert.Equal(t, DBConfig{Host: "db", Password: "from-env"}, cfg.Databases["reporting"])
}

func TestMapEntryGainsAFieldTheFileOmits(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_DATABASES_REPORTING_PASSWORD", "from-env")

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "databases:\n  reporting:\n    host: db\n"),
	})
	require.NoError(t, err)
	assert.Equal(t, DBConfig{Host: "db", Password: "from-env"}, cfg.Databases["reporting"])
}

func TestMapEntryFromDefaultsIsOverridden(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_LABELS_TEAM", "platform")

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Defaults: testConfig{Labels: map[string]string{"team": "core"}},
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"team": "platform"}, cfg.Labels)
}

func TestMapEntryCantBeCreatedFromTheEnvironment(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_DATABASES_AUDIT_PASSWORD", "from-env")

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "databases:\n  reporting:\n    host: db\n"),
	})
	require.NoError(t, err)
	assert.NotContains(t, cfg.Databases, "audit")
}

func TestEmptyMapEntryInTheFileIsFilledFromTheEnvironment(t *testing.T) {
	for _, tt := range []struct{ name, file, contents string }{
		{"an empty map", "config.yaml", "databases: {reporting: {}}"},
		{"children commented out", "config.yaml", "databases:\n  reporting:\n    # host: db"},
		{"a child with no value", "config.yaml", "databases:\n  reporting:\n    host:"},
		{"a mixed-case name", "config.json", `{"databases": {"Reporting": {}}}`},
		{"an empty table", "config.toml", "[databases.reporting]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolate(t)
			t.Setenv("MY_SVC_DATABASES_REPORTING_HOST", "db")
			t.Setenv("MY_SVC_DATABASES_REPORTING_PASSWORD", "from-env")

			cfg, err := configloader.Load(configloader.Options[testConfig]{
				Name:     name,
				Filename: writeFile(t, t.TempDir(), tt.file, tt.contents+"\n"),
			})
			require.NoError(t, err)
			assert.Equal(t, map[string]DBConfig{"reporting": {Host: "db", Password: "from-env"}}, cfg.Databases)
		})
	}
}

func TestEmptyMapEntryInTheFileLoads(t *testing.T) {
	type tenant struct {
		Databases map[string]*DBConfig `mapstructure:"databases"`
	}

	type config struct {
		Databases map[string]DBConfig `mapstructure:"databases"`
		Labels    map[string]string   `mapstructure:"labels"`
		Tenants   map[string]tenant   `mapstructure:"tenants"`
	}

	for _, tt := range []struct {
		name, contents string
		defaults, want config
	}{
		{
			name:     "with nothing set",
			contents: "databases: {reporting: {}}",
			want:     config{Databases: map[string]DBConfig{"reporting": {}}},
		},
		{
			name:     "beside its default",
			contents: "databases:\n  reporting:",
			defaults: config{Databases: map[string]DBConfig{"reporting": {Host: "db"}}},
			want:     config{Databases: map[string]DBConfig{"reporting": {Host: "db"}}},
		},
		{
			name:     "named by a number",
			contents: "databases: {1: {}}",
			want:     config{Databases: map[string]DBConfig{"1": {}}},
		},
		{
			name:     "within an entry, behind a pointer",
			contents: "tenants: {acme: {databases: {main: }}, initech: {}}",
			want: config{Tenants: map[string]tenant{
				"acme":    {Databases: map[string]*DBConfig{"main": {}}},
				"initech": {},
			}},
		},
		{
			name:     "but not one that holds a value of its own",
			contents: "labels: {team: }",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolate(t)

			cfg, err := configloader.Load(configloader.Options[config]{
				Name:     name,
				Filename: configFile(t, tt.contents+"\n"),
				Defaults: tt.defaults,
			})
			require.NoError(t, err)
			assert.Equal(t, tt.want, cfg)
		})
	}
}

func TestEmptyMapEntryHoldingAValueIsSettableFromTheEnvironment(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_LABELS_TEAM", "core")

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "labels:\n  team:\n"),
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"team": "core"}, cfg.Labels)
}

func TestEmptyMapEntryIsValidated(t *testing.T) {
	isolate(t)

	type config struct {
		Databases map[string]struct {
			Host string `mapstructure:"host" validate:"required"`
		} `mapstructure:"databases" validate:"dive"`
	}

	_, err := configloader.Load(configloader.Options[config]{
		Name:     name,
		Filename: configFile(t, "databases: {reporting: {}}\n"),
	})
	require.ErrorContains(t, err, "databases.reporting.host")
}

func TestEmptyOptionalSectionInTheFileStaysNil(t *testing.T) {
	for _, contents := range []string{"cache: {}\n", "cache:\n", "cache:\n  ttl:\n", "databases: {}\n", "databases:\n"} {
		t.Run(contents, func(t *testing.T) {
			isolate(t)

			cfg, err := configloader.Load(configloader.Options[testConfig]{
				Name:     name,
				Filename: configFile(t, contents),
			})
			require.NoError(t, err)
			assert.Zero(t, cfg)
		})
	}
}

func TestSectionNamedVariableShadowsNothing(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_HTTP", "shadow")

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "http:\n  port: 9090\n"),
	})
	require.NoError(t, err)
	assert.Equal(t, 9090, cfg.HTTP.Port)
}

func TestUnknownPrefixedVariableChangesNothing(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_HTTP_PROT", "9191")

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "http:\n  port: 9090\n"),
	})
	require.NoError(t, err)
	assert.Equal(t, HTTPConfig{Port: 9090}, cfg.HTTP)
}

func TestFileVariableBesideAPlainKey(t *testing.T) {
	isolate(t)

	records, logger := newCapture()
	path := writeFile(t, t.TempDir(), "password", "from-secret\n")
	t.Setenv("MY_SVC_DB_PASSWORD_FILE", path)

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "db:\n  password: from-file\n"),
		Logger:   logger,
	})
	require.NoError(t, err)
	assert.Equal(t, "from-file", cfg.DB.Password)
	assert.NotContains(t, records.rendered(), "MY_SVC_DB_PASSWORD_FILE")
	assert.NotContains(t, records.rendered(), path)
}

func TestFileVariableNamingAMissingFileIsIgnored(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_DB_PASSWORD_FILE", filepath.Join(t.TempDir(), "password"))

	cfg, err := configloader.Load(configloader.Options[testConfig]{Name: name})
	require.NoError(t, err)
	assert.Empty(t, cfg.DB.Password)
}

func TestSecretStaysOutOfTheEnvironment(t *testing.T) {
	isolate(t)

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "db:\n  password: s3cret\n"),
	})
	require.NoError(t, err)
	require.Equal(t, "s3cret", cfg.DB.Password)

	_, set := os.LookupEnv("MY_SVC_DB_PASSWORD")
	assert.False(t, set)
}

func TestNullSectionInTheFileDoesntHideTheEnvironment(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_HTTP_PORT", "9191")

	cfg, err := configloader.Load(configloader.Options[testConfig]{
		Name:     name,
		Filename: configFile(t, "http:\nlabels:\n"),
		Defaults: testConfig{HTTP: HTTPConfig{Port: 8080}},
	})
	require.NoError(t, err)
	assert.Equal(t, 9191, cfg.HTTP.Port)
}

func TestLoadedConfigSharesNothingWithDefaults(t *testing.T) {
	isolate(t)

	type config struct {
		Extra any              `mapstructure:"extra"`
		Hosts []string         `mapstructure:"hosts"`
		Tags  map[string][]int `mapstructure:"tags"`
	}

	o := configloader.Options[config]{
		Name: name,
		Defaults: config{
			Extra: map[string]any{"a": []any{1}},
			Hosts: []string{"a.example.com"},
			Tags:  map[string][]int{"x": {1}},
		},
	}

	first, err := configloader.Load(o)
	require.NoError(t, err)

	first.Extra.(map[string]any)["a"].([]any)[0] = 99
	first.Hosts[0] = "changed.example.com"
	first.Tags["x"][0] = 99

	second, err := configloader.Load(o)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"a": []any{1}}, second.Extra)
	assert.Equal(t, []string{"a.example.com"}, second.Hosts)
	assert.Equal(t, map[string][]int{"x": {1}}, second.Tags)
	assert.Equal(t, map[string]any{"a": []any{1}}, o.Defaults.Extra)
}

func TestReportsAKeyFromTheEnvironment(t *testing.T) {
	isolate(t)
	t.Setenv("MY_SVC_HTTP_PORT", "9191")

	records, logger := newCapture()

	_, err := configloader.Load(configloader.Options[testConfig]{Name: name, Logger: logger})
	require.NoError(t, err)
	assert.Contains(t, records.all(), record{
		Level:   slog.LevelDebug,
		Message: "config key set from environment",
		Attrs:   map[string]any{"key": "http.port", "env": "MY_SVC_HTTP_PORT"},
	})
	assert.NotContains(t, records.rendered(), "9191")
}

func TestReportsAKeyFromASecretFile(t *testing.T) {
	isolate(t)

	records, logger := newCapture()
	path := writeFile(t, t.TempDir(), "password", "s3cret\n")
	t.Setenv("MY_SVC_DB_PASSWORD_FILE", path)

	_, err := configloader.Load(configloader.Options[testConfig]{Name: name, Logger: logger})
	require.NoError(t, err)
	assert.NotContains(t, records.rendered(), "MY_SVC_DB_PASSWORD_FILE")
	assert.NotContains(t, records.rendered(), path)
	assert.NotContains(t, records.rendered(), "s3cret")
}
