package mysqlclient_test

import (
	"bytes"
	"context"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"go.saifmahmud.name/pkg/mysql/mysqlclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestProviderScansTimesInUTC(t *testing.T) {
	t.Parallel()

	driverCfg, err := mysqlclient.DriverConfig(mysqlclient.Spec{Config: mysqlclient.Config{Host: "db.internal"}})
	require.NoError(t, err)

	assert.True(t, driverCfg.ParseTime)
	assert.Equal(t, time.UTC, driverCfg.Loc)
	assert.Equal(t, map[string]string{"time_zone": "'+00:00'"}, driverCfg.Params, "the session reads TIMESTAMPs in UTC")
}

func TestProviderNeverLogsThePassword(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	path := writeFile(t, t.TempDir(), "password", "s3cret")
	cfg := mysqlclient.Config{Host: "db.internal", User: "app", Password: fileURI[string](path)}

	build(t, mysqlclient.ProviderParams{Logger: slog.New(slog.NewTextHandler(&buf, nil))}, cfg,
		mysqlclient.WithName("orders"))

	assert.Contains(t, buf.String(), "mysql password loaded")
	assert.Contains(t, buf.String(), "client=orders")
	assert.NotContains(t, buf.String(), "s3cret")
}

func TestProviderFailsOnAnUnreadablePassword(t *testing.T) {
	t.Parallel()

	cfg := mysqlclient.Config{Host: "db.internal", Password: fileURI[string](t.TempDir() + "/missing")}

	_, err := mysqlclient.NewProvider(mysqlclient.ProviderParams{})(mysqlclient.Spec{Config: cfg})

	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestProviderTLSGoesOnTheConfig(t *testing.T) {
	t.Parallel()

	driverCfg, err := mysqlclient.DriverConfig(mysqlclient.Spec{Config: mysqlclient.Config{
		Host: "db.internal",
		TLS:  tlsconfig.ClientConfig{Enabled: true, ServerName: "mysql.internal"},
	}})
	require.NoError(t, err)

	require.NotNil(t, driverCfg.TLS)
	assert.Equal(t, "mysql.internal", driverCfg.TLS.ServerName)
	assert.Empty(t, driverCfg.TLSConfig, "the driver's global registry is never used")
	assert.False(t, driverCfg.AllowFallbackToPlaintext)
}

func TestProviderFailsOnAnUnreadableCA(t *testing.T) {
	t.Parallel()

	cfg := mysqlclient.Config{
		Host: "db.internal",
		TLS:  tlsconfig.ClientConfig{Enabled: true, CA: fileURI[[]byte](t.TempDir() + "/missing.pem")},
	}

	_, err := mysqlclient.NewProvider(mysqlclient.ProviderParams{})(mysqlclient.Spec{Config: cfg})

	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestProviderConnectFailureNamesTheAddress(t *testing.T) {
	t.Parallel()

	port := closedPort(t)
	spec := mysqlclient.Spec{
		Config:         mysqlclient.Config{Host: "127.0.0.1", Port: port},
		ConnectTimeout: time.Second,
	}

	err := buildSpec(t, mysqlclient.ProviderParams{}, spec).PingContext(t.Context())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "connecting to 127.0.0.1:")
}

func TestProviderConnectTimeoutBoundsTheHandshake(t *testing.T) {
	t.Parallel()

	// Nothing accepts from the listener, so the kernel completes the TCP connection and no greeting follows.
	l, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	addr, err := netip.ParseAddrPort(l.Addr().String())
	require.NoError(t, err)

	db := buildSpec(t, mysqlclient.ProviderParams{}, mysqlclient.Spec{
		Config:         mysqlclient.Config{Host: addr.Addr().String(), Port: int(addr.Port())},
		ConnectTimeout: 100 * time.Millisecond,
	})

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	err = db.PingContext(ctx)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorContains(t, err, "connecting to 127.0.0.1:")
	assert.NoError(t, ctx.Err(), "the connect timeout ended the attempt, not the caller's context")
}

// The globals are process-wide, so the test can't run in parallel.
func TestProviderNeverUsesTheGlobals(t *testing.T) {
	restoreGlobals(t)

	global := newTelemetryRecorder(t)
	local := newTelemetryRecorder(t)

	otel.SetTracerProvider(global.tp) //nolint:forbidigo // the test checks the globals stay unused
	otel.SetMeterProvider(global.mp)  //nolint:forbidigo // the test checks the globals stay unused

	spec := mysqlclient.Spec{
		Config:         mysqlclient.Config{Host: "127.0.0.1", Port: closedPort(t)},
		ConnectTimeout: time.Second,
	}

	for name, p := range map[string]mysqlclient.ProviderParams{
		"none":        {},
		"tracer only": {TracerProvider: local.tp},
		"meter only":  {MeterProvider: local.mp},
	} {
		db := buildSpec(t, p, spec)

		ctx, parent := global.tp.Tracer("test").Start(t.Context(), "parent")
		require.Error(t, db.PingContext(ctx), name)
		parent.End()
	}

	assert.Len(t, global.spans.Ended(), 3, "only the test's own parent spans")
	assert.Empty(t, global.collect(t))
	assert.NotEmpty(t, local.spans.Ended(), "the tracer-only pool traced its connect attempt")
}

func TestProviderTLSVerifiesTheHostByDefault(t *testing.T) {
	t.Parallel()

	driverCfg, err := mysqlclient.DriverConfig(mysqlclient.Spec{Config: mysqlclient.Config{
		Host: "db.internal",
		TLS:  tlsconfig.ClientConfig{Enabled: true},
	}})
	require.NoError(t, err)

	assert.Equal(t, "db.internal", driverCfg.TLS.ServerName)
}

func TestProviderRoutesTheDriversLogToTheLogger(t *testing.T) {
	t.Parallel()

	// A server that hangs up before its handshake makes the driver log the read error.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	go func() {
		for {
			conn, acceptErr := l.Accept()
			if acceptErr != nil {
				return
			}

			_ = conn.Close()
		}
	}()

	var buf syncBuffer

	host, port, err := net.SplitHostPort(l.Addr().String())
	require.NoError(t, err)

	portNum, err := strconv.Atoi(port)
	require.NoError(t, err)

	db := buildSpec(t, mysqlclient.ProviderParams{Logger: slog.New(slog.NewTextHandler(&buf, nil))},
		mysqlclient.Spec{
			Config:         mysqlclient.Config{Host: host, Port: portNum},
			ConnectTimeout: time.Second,
		}, mysqlclient.WithName("orders"))

	require.Error(t, db.PingContext(t.Context()))
	assert.Contains(t, buf.String(), `msg="mysql driver"`)
	assert.Contains(t, buf.String(), "client=orders")
}

func TestProviderKeepsATimeZoneInAnyCase(t *testing.T) {
	t.Parallel()

	driverCfg, err := mysqlclient.DriverConfig(mysqlclient.Spec{
		Config: mysqlclient.Config{Host: "db.internal"},
		Params: map[string]string{"TIME_ZONE": "'+02:00'"},
	})
	require.NoError(t, err)

	assert.Equal(t, map[string]string{"TIME_ZONE": "'+02:00'"}, driverCfg.Params, "no UTC default beside it")
}

func TestProviderRecordsTheDriversErrorType(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	spec := mysqlclient.Spec{
		Config:         mysqlclient.Config{Host: "127.0.0.1", Port: closedPort(t)},
		ConnectTimeout: time.Second,
	}

	err := buildSpec(t, mysqlclient.ProviderParams{MeterProvider: rec.mp}, spec).PingContext(t.Context())
	require.ErrorContains(t, err, "connecting to 127.0.0.1:", "the caller's error still names the address")

	duration, found := rec.collect(t)["db.client.operation.duration"]
	require.True(t, found)

	histogram, isHistogram := duration.Data.(metricdata.Histogram[float64])
	require.True(t, isHistogram)

	var types []string

	for _, p := range histogram.DataPoints {
		if v, failed := p.Attributes.Value("error.type"); failed {
			types = append(types, v.AsString())
		}
	}

	assert.Contains(t, types, "*net.OpError", "the driver's own error type, not the wrapper's")
}
