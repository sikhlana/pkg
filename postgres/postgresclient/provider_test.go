package postgresclient_test

import (
	"bytes"
	"io/fs"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/postgres/postgresclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// password returns the password pool would send on its next connection.
func password(t *testing.T, cfg postgresclient.Config, opts ...postgresclient.Option) string {
	t.Helper()

	poolCfg := build(t, postgresclient.ProviderParams{}, cfg, opts...).Config()
	cc := poolCfg.ConnConfig.Copy()

	if poolCfg.BeforeConnect != nil {
		require.NoError(t, poolCfg.BeforeConnect(t.Context(), cc))
	}

	return cc.Password
}

func TestProviderSendsNoPasswordWhenUnset(t *testing.T) {
	t.Parallel()

	assert.Empty(t, password(t, postgresclient.Config{Host: "db.internal", User: "app"}))
}

func TestProviderSendsALiteralPassword(t *testing.T) {
	t.Parallel()

	cfg := postgresclient.Config{Host: "db.internal", User: "app", Password: configvalue.Literal("s3cret")}

	assert.Equal(t, "s3cret", password(t, cfg))
}

func TestProviderRereadsAFilePasswordPerConnection(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := writeFile(t, dir, "password", "first\n")
	cfg := postgresclient.Config{Host: "db.internal", User: "app", Password: fileURI[string](path)}

	poolCfg := buildSpec(
		t,
		postgresclient.ProviderParams{},
		postgresclient.Spec{Config: cfg, ReloadInterval: time.Millisecond},
	).Config()
	cc := poolCfg.ConnConfig.Copy()

	require.NoError(t, poolCfg.BeforeConnect(t.Context(), cc))
	assert.Equal(t, "first", cc.Password)

	writeFile(t, dir, "password", "second\n")

	assert.Eventually(t, func() bool {
		next := poolCfg.ConnConfig.Copy()

		return poolCfg.BeforeConnect(t.Context(), next) == nil && next.Password == "second"
	}, time.Second, 5*time.Millisecond)
}

func TestProviderNeverLogsThePassword(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	path := writeFile(t, t.TempDir(), "password", "s3cret")
	cfg := postgresclient.Config{Host: "db.internal", User: "app", Password: fileURI[string](path)}

	build(t, postgresclient.ProviderParams{Logger: slog.New(slog.NewTextHandler(&buf, nil))}, cfg,
		postgresclient.WithName("orders"))

	assert.Contains(t, buf.String(), "postgres password loaded")
	assert.Contains(t, buf.String(), "client=orders")
	assert.NotContains(t, buf.String(), "s3cret")
}

func TestProviderFailsOnAnUnreadablePassword(t *testing.T) {
	t.Parallel()

	cfg := postgresclient.Config{Host: "db.internal", User: "app", Password: fileURI[string](t.TempDir() + "/missing")}

	_, err := postgresclient.NewProvider(postgresclient.ProviderParams{})(postgresclient.Spec{Config: cfg})

	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestProviderTLSVerifiesTheHostByDefault(t *testing.T) {
	t.Parallel()

	cfg := postgresclient.Config{Host: "db.internal", User: "app", TLS: tlsconfig.ClientConfig{Enabled: true}}
	cc := build(t, postgresclient.ProviderParams{}, cfg).Config().ConnConfig

	require.NotNil(t, cc.TLSConfig)
	assert.Equal(t, "db.internal", cc.TLSConfig.ServerName)
	assert.Empty(t, cc.Fallbacks, "a failed handshake never falls back to plaintext")
}

func TestProviderTLSKeepsTheServerName(t *testing.T) {
	t.Parallel()

	cfg := postgresclient.Config{
		Host: "10.0.0.5",
		User: "app",
		TLS:  tlsconfig.ClientConfig{Enabled: true, ServerName: "db.internal"},
	}
	cc := build(t, postgresclient.ProviderParams{}, cfg).Config().ConnConfig

	assert.Equal(t, "db.internal", cc.TLSConfig.ServerName)
}

func TestProviderTLSDisabledIsPlaintextOnly(t *testing.T) {
	t.Parallel()

	cc := build(t, postgresclient.ProviderParams{}, postgresclient.Config{Host: "db.internal", User: "app"}).
		Config().ConnConfig

	assert.Nil(t, cc.TLSConfig)
	assert.Empty(t, cc.Fallbacks)
}

func TestProviderFailsOnAnUnreadableCA(t *testing.T) {
	t.Parallel()

	cfg := postgresclient.Config{
		Host: "db.internal",
		User: "app",
		TLS:  tlsconfig.ClientConfig{Enabled: true, CA: fileURI[[]byte](t.TempDir() + "/missing.pem")},
	}

	_, err := postgresclient.NewProvider(postgresclient.ProviderParams{})(postgresclient.Spec{Config: cfg})

	require.ErrorIs(t, err, fs.ErrNotExist)
}

// The environment is process-wide, so the test can't run in parallel.
func TestProviderIgnoresTheEnvironment(t *testing.T) {
	env := map[string]string{
		"PGHOST":               "evil.example",
		"PGPORT":               "not-a-port",
		"PGUSER":               "evil",
		"PGPASSWORD":           "evil",
		"PGDATABASE":           "evil",
		"PGPASSFILE":           "/nonexistent/pgpass",
		"PGAPPNAME":            "evil",
		"PGOPTIONS":            "-c search_path=evil",
		"PGTZ":                 "Mars/Olympus",
		"PGCONNECT_TIMEOUT":    "forever",
		"PGSSLMODE":            "verify-full",
		"PGSSLROOTCERT":        "/nonexistent/root.crt",
		"PGSSLCERT":            "/nonexistent/client.crt",
		"PGSSLKEY":             "/nonexistent/client.key",
		"PGSSLCERTMODE":        "bogus",
		"PGSSLNEGOTIATION":     "direct",
		"PGTARGETSESSIONATTRS": "bogus",
		"PGMINPROTOCOLVERSION": "bogus",
		"PGMAXPROTOCOLVERSION": "bogus",
		"PGCHANNELBINDING":     "bogus",
		"PGREQUIREAUTH":        "bogus",
	}

	for k, v := range env {
		t.Setenv(k, v)
	}

	cc := buildSpec(t, postgresclient.ProviderParams{}, postgresclient.Spec{
		Config: postgresclient.Config{Host: "db.internal", User: "app"},
		Params: map[string]string{"application_name": "orders"},
	}).Config().ConnConfig

	assert.Equal(t, "db.internal", cc.Host)
	assert.Equal(t, uint16(5432), cc.Port)
	assert.Equal(t, "app", cc.User)
	assert.Empty(t, cc.Database)
	assert.Empty(t, cc.Password)
	assert.Equal(t, map[string]string{"application_name": "orders"}, cc.RuntimeParams)
	assert.Equal(t, 10*time.Second, cc.ConnectTimeout)
	assert.Nil(t, cc.TLSConfig)
	assert.Empty(t, cc.Fallbacks)
	assert.Empty(t, cc.SSLNegotiation)
	assert.Nil(t, cc.ValidateConnect)
	assert.Equal(t, "3.0", cc.MaxProtocolVersion)
}

func TestProviderInstrumentsWithAProvider(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	cfg := postgresclient.Config{Host: "db.internal", User: "app"}

	assert.NotNil(t, build(t, postgresclient.ProviderParams{TracerProvider: rec.tp}, cfg).Config().ConnConfig.Tracer)
	assert.NotNil(t, build(t, postgresclient.ProviderParams{MeterProvider: rec.mp}, cfg).Config().ConnConfig.Tracer)
	assert.Nil(t, build(t, postgresclient.ProviderParams{}, cfg).Config().ConnConfig.Tracer)
}

// The globals are process-wide, so the test can't run in parallel.
func TestProviderNeverUsesTheGlobals(t *testing.T) {
	restoreGlobals(t)

	global := newTelemetryRecorder(t)
	local := newTelemetryRecorder(t)

	otel.SetTracerProvider(global.tp) //nolint:forbidigo // the test checks the globals stay unused
	otel.SetMeterProvider(global.mp)  //nolint:forbidigo // the test checks the globals stay unused

	spec := postgresclient.Spec{
		Config:         postgresclient.Config{Host: "127.0.0.1", Port: closedPort(t), User: "app"},
		ConnectTimeout: time.Second,
	}

	for name, p := range map[string]postgresclient.ProviderParams{
		"none":        {},
		"tracer only": {TracerProvider: local.tp},
		"meter only":  {MeterProvider: local.mp},
	} {
		pool := buildSpec(t, p, spec)

		ctx, parent := global.tp.Tracer("test").Start(t.Context(), "parent")
		require.Error(t, pool.Ping(ctx), name)
		parent.End()
	}

	assert.Len(t, global.spans.Ended(), 3, "only the test's own parent spans")
	assert.Empty(t, global.collect(t))
	assert.NotEmpty(t, local.collect(t), "the meter-only pool recorded its connect attempt")
}

// The environment is process-wide, so the test can't run in parallel.
func TestProviderRefusesTheServiceEnvironment(t *testing.T) {
	for _, name := range []string{"PGSERVICE", "PGSERVICEFILE"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "orders")

			_, err := postgresclient.NewProvider(postgresclient.ProviderParams{})(
				postgresclient.Spec{Config: postgresclient.Config{Host: "db.internal", User: "app"}},
			)

			require.ErrorIs(t, err, postgresclient.ErrServiceEnvironment)
			assert.Contains(t, err.Error(), name)
			assert.NotContains(t, err.Error(), "orders", "the error names the variable, never its value")
		})
	}
}
