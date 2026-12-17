package redisclient_test

import (
	"bytes"
	"io/fs"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/redis/redisclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestProviderChoosesTheTopology(t *testing.T) {
	t.Parallel()

	single := build(
		t,
		redisclient.ProviderParams{},
		redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}}},
	)
	assert.IsType(t, &redis.Client{}, single)
	assert.Equal(t, "cache.internal:6379", single.(*redis.Client).Options().Addr)

	several := build(
		t,
		redisclient.ProviderParams{},
		redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"a:6379", "b:6379", "c:6379"}}},
	)
	assert.IsType(t, &redis.ClusterClient{}, several)

	flagged := build(
		t,
		redisclient.ProviderParams{},
		redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"a:6379"}, Cluster: true}},
	)
	assert.IsType(t, &redis.ClusterClient{}, flagged)

	sentinel := build(t, redisclient.ProviderParams{}, redisclient.Config{
		Topology: redisclient.Topology{Addrs: []string{"s1:26379", "s2:26379"}, MasterName: "primary"},
	})
	assert.IsType(t, &redis.Client{}, sentinel)
	assert.Equal(t, "FailoverClient", sentinel.(*redis.Client).Options().Addr)
}

func TestProviderLeavesThePoolWaitToTheContext(t *testing.T) {
	t.Parallel()

	for name, spec := range map[string]redisclient.Spec{
		"no read timeout": {Config: redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}}}},
		"a read timeout": {
			Config:   redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}}},
			Settings: redisclient.Settings{ReadTimeout: time.Second},
		},
	} {
		rdb := buildSpec(t, redisclient.ProviderParams{}, spec)

		// go-redis would otherwise give up waiting for a connection after 30s, or the read timeout and a second.
		assert.Greater(t, rdb.(*redis.Client).Options().PoolTimeout, 24*time.Hour, name)
	}
}

func TestProviderMapsTheTopology(t *testing.T) {
	t.Parallel()

	uo, err := redisclient.UniversalOptions(redisclient.Spec{Config: redisclient.Config{
		Topology: redisclient.Topology{
			Addrs:            []string{"s1:26379", "s2:26379"},
			MasterName:       "primary",
			SentinelUser:     "sentinel",
			SentinelPassword: configvalue.Literal("sentinel-pw"),
		},
	}})
	require.NoError(t, err)

	assert.Equal(t, "primary", uo.MasterName)
	assert.False(t, uo.IsClusterMode)
	assert.Equal(t, "sentinel", uo.SentinelUsername)
	assert.Equal(t, "sentinel-pw", uo.SentinelPassword)

	uo, err = redisclient.UniversalOptions(
		redisclient.Spec{
			Config: redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"a:6379"}, Cluster: true}},
		},
	)
	require.NoError(t, err)

	assert.True(t, uo.IsClusterMode)
}

func TestProviderSendsNoPasswordWhenUnset(t *testing.T) {
	t.Parallel()

	uo, err := redisclient.UniversalOptions(
		redisclient.Spec{
			Config: redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}}},
		},
	)
	require.NoError(t, err)

	assert.Nil(t, uo.CredentialsProviderContext)
	assert.Empty(t, uo.Password)
	assert.False(t, uo.AuthEmptyPassword, "the default user, no AUTH")
}

func TestProviderAuthenticatesAUserWithoutAPassword(t *testing.T) {
	t.Parallel()

	uo, err := redisclient.UniversalOptions(redisclient.Spec{Config: redisclient.Config{
		Topology: redisclient.Topology{Addrs: []string{"s1:26379"}, MasterName: "primary", SentinelUser: "sentinel"},
		User:     "app",
	}})
	require.NoError(t, err)

	assert.Equal(t, "app", uo.Username)
	assert.True(t, uo.AuthEmptyPassword)
	assert.Equal(t, "sentinel", uo.SentinelUsername)
	assert.True(t, uo.SentinelAuthEmptyPassword)
}

func TestProviderRereadsAFilePasswordPerConnection(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := writeFile(t, dir, "password", "first\n")

	rdb := buildSpec(t, redisclient.ProviderParams{}, redisclient.Spec{
		Config: redisclient.Config{
			Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}},
			User:     "app",
			Password: fileURI[string](path),
		},
		ReloadInterval: time.Millisecond,
	})

	credentials := rdb.(*redis.Client).Options().CredentialsProviderContext

	user, password, err := credentials(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "app", user)
	assert.Equal(t, "first", password)

	writeFile(t, dir, "password", "second\n")

	assert.Eventually(t, func() bool {
		_, next, nextErr := credentials(t.Context())

		return nextErr == nil && next == "second"
	}, time.Second, 5*time.Millisecond)
}

func TestProviderNeverLogsThePasswords(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	dir := t.TempDir()
	cfg := redisclient.Config{
		Topology: redisclient.Topology{
			Addrs:            []string{"s1:26379"},
			MasterName:       "primary",
			SentinelPassword: fileURI[string](writeFile(t, dir, "sentinel", "sentinel-s3cret")),
		},
		Password: fileURI[string](writeFile(t, dir, "password", "s3cret")),
	}

	build(t, redisclient.ProviderParams{Logger: slog.New(slog.NewTextHandler(&buf, nil))}, cfg,
		redisclient.WithName("sessions"))

	assert.Contains(t, buf.String(), "redis password loaded")
	assert.Contains(t, buf.String(), "redis sentinel password loaded")
	assert.Contains(t, buf.String(), "client=sessions")
	assert.NotContains(t, buf.String(), "s3cret")
}

func TestProviderFailsOnAnUnreadablePassword(t *testing.T) {
	t.Parallel()

	for _, cfg := range []redisclient.Config{
		{Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}}, Password: fileURI[string](t.TempDir() + "/missing")},
		{
			Topology: redisclient.Topology{Addrs: []string{"s1:26379"}, MasterName: "primary", SentinelPassword: fileURI[string](t.TempDir() + "/missing")},
		},
	} {
		_, err := redisclient.NewProvider(redisclient.ProviderParams{})(redisclient.Spec{Config: cfg})

		require.ErrorIs(t, err, fs.ErrNotExist)
	}
}

func TestProviderFailsOnAnUnreadableCA(t *testing.T) {
	t.Parallel()

	cfg := redisclient.Config{
		Topology: redisclient.Topology{Addrs: []string{"cache.internal:6379"}},
		TLS:      tlsconfig.ClientConfig{Enabled: true, CA: fileURI[[]byte](t.TempDir() + "/missing.pem")},
	}

	_, err := redisclient.NewProvider(redisclient.ProviderParams{})(redisclient.Spec{Config: cfg})

	require.ErrorIs(t, err, fs.ErrNotExist)
}

// The globals are process-wide, so the test can't run in parallel.
func TestProviderNeverUsesTheGlobals(t *testing.T) {
	restoreGlobals(t)

	global := newTelemetryRecorder(t)
	local := newTelemetryRecorder(t)

	otel.SetTracerProvider(global.tp) //nolint:forbidigo // the test checks the globals stay unused
	otel.SetMeterProvider(global.mp)  //nolint:forbidigo // the test checks the globals stay unused

	spec := redisclient.Spec{
		Config: redisclient.Config{
			Topology: redisclient.Topology{Addrs: []string{"127.0.0.1:" + strconv.Itoa(closedPort(t))}},
		},
		ConnectTimeout: time.Second,
	}

	for name, p := range map[string]redisclient.ProviderParams{
		"none":   {},
		"tracer": {TracerProvider: local.tp},
	} {
		rdb := buildSpec(t, p, spec)

		ctx, parent := global.tp.Tracer("test").Start(t.Context(), "parent")
		require.Error(t, rdb.Set(ctx, "k", "v", 0).Err(), name)
		parent.End()
	}

	assert.Len(t, global.spans.Ended(), 2, "only the test's own parent spans")
	assert.Empty(t, global.collect(t))
	assert.NotEmpty(t, local.spans.Ended(), "the traced client traced its command")
}
