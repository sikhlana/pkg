package metric_test

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/telemetry"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestExportsOverHTTP(t *testing.T) {
	for _, tt := range temporalities {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			t.Setenv("OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE", tt.preference)

			c := newCollector(t)

			run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: c.URL}))

			requests := c.all()
			require.Len(t, requests, 1, "exported on stop")
			assert.Equal(t, "/v1/metrics", requests[0].Path)
			assert.Equal(t, "application/x-protobuf", requests[0].Header.Get("Content-Type"))
			assert.Equal(t, []point{{Value: 1, Temporality: tt.want}}, c.served())
		})
	}
}

func TestHeaders(t *testing.T) {
	t.Run("from the config", func(t *testing.T) {
		setup(t)

		c := newCollector(t)

		run(t, &recorder{}, fx.Supply(telemetry.Config{
			Endpoint: c.URL,
			Headers:  map[string]string{"authorization": "Bearer x"},
		}))

		requests := c.metrics()
		require.Len(t, requests, 1)
		assert.Equal(t, "Bearer x", requests[0].Header.Get("Authorization"))
	})

	t.Run("from the environment, beside the config's endpoint", func(t *testing.T) {
		setup(t)
		t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "authorization=Bearer y")

		c := newCollector(t)

		run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: c.URL}))

		requests := c.metrics()
		require.Len(t, requests, 1)
		assert.Equal(t, "Bearer y", requests[0].Header.Get("Authorization"))
	})
}

func TestTLS(t *testing.T) {
	t.Run("a private CA", func(t *testing.T) {
		setup(t)

		trusted := newPKI(t)
		c := newTLSCollector(t, trusted.Leaf)

		run(t, &recorder{}, fx.Supply(telemetry.Config{
			Endpoint: c.URL,
			TLS:      tlsconfig.ClientConfig{Enabled: true, CA: fileURI(trusted.CAFile), ServerName: "127.0.0.1"},
		}))

		assert.Len(t, c.served(), 1)
	})

	t.Run("an untrusted collector", func(t *testing.T) {
		setup(t)
		t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "500")

		c := newTLSCollector(t, newPKI(t).Leaf)
		rec := &recorder{}

		run(t, rec, fx.Supply(telemetry.Config{
			Endpoint: c.URL,
			TLS:      tlsconfig.ClientConfig{Enabled: true, CA: fileURI(newPKI(t).CAFile), ServerName: "127.0.0.1"},
		}))

		assert.Empty(t, c.all())
		assert.NotEmpty(t, rec.at(slog.LevelWarn), "the failure is logged")
	})
}

func TestPlaintextConfigBeatsEnvironmentTLS(t *testing.T) {
	setup(t)
	t.Setenv("OTEL_EXPORTER_OTLP_CERTIFICATE", newPKI(t).CAFile)

	c := newCollector(t)

	run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: c.URL}))

	assert.Len(t, c.served(), 1)
}

func TestTLSOnlyForHTTPS(t *testing.T) {
	setup(t)

	c := newCollector(t)

	// An unvalidated Config pairing TLS with a plaintext endpoint still exports in plaintext.
	run(t, &recorder{}, fx.Supply(telemetry.Config{
		Endpoint: c.URL,
		TLS:      tlsconfig.ClientConfig{Enabled: true, CA: fileURI(newPKI(t).CAFile)},
	}))

	assert.Len(t, c.served(), 1)
}

func TestProtocol(t *testing.T) {
	t.Run("gRPC asked for, HTTP linked", func(t *testing.T) {
		setup(t)
		t.Setenv("OTEL_EXPORTER_OTLP_METRICS_PROTOCOL", "grpc")

		err := buildErr(fx.Supply(telemetry.Config{Endpoint: newCollector(t).URL}))

		require.ErrorIs(t, err, telemetry.ErrUnsupportedProtocol)
		assert.Contains(
			t,
			err.Error(),
			`OTEL_EXPORTER_OTLP_METRICS_PROTOCOL is "grpc", and the exporter speaks http/protobuf`,
		)
	})

	t.Run("JSON asked for, HTTP linked", func(t *testing.T) {
		setup(t)
		t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/json")

		err := buildErr(fx.Supply(telemetry.Config{Endpoint: newCollector(t).URL}))

		require.ErrorIs(t, err, telemetry.ErrUnsupportedProtocol)
		assert.Contains(
			t,
			err.Error(),
			`OTEL_EXPORTER_OTLP_PROTOCOL is "http/json", and the exporter speaks http/protobuf`,
		)
	})

	t.Run("protobuf asked for, ignoring case and space", func(t *testing.T) {
		setup(t)
		t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", " HTTP/Protobuf ")

		c := newCollector(t)

		run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: c.URL}))

		assert.Len(t, c.served(), 1)
	})

	t.Run("ignored when metrics are disabled", func(t *testing.T) {
		setup(t)
		t.Setenv("OTEL_METRICS_EXPORTER", "none")
		t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "grpc")

		require.NoError(t, buildErr(fx.Supply(telemetry.Config{Endpoint: newCollector(t).URL})))
	})
}
