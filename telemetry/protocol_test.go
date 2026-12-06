package telemetry_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/telemetry"
)

func TestCheckProtocol(t *testing.T) {
	httpProtocols := []string{telemetry.ProtocolHTTPProtobuf, telemetry.ProtocolHTTPJSON}

	tests := []struct {
		name    string
		signal  string
		env     map[string]string
		wantVar string
	}{
		{name: "nothing set", signal: "TRACES"},
		{
			name:   "a protocol the exporter speaks, ignoring case and space",
			signal: "METRICS",
			env:    map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": " HTTP/JSON "},
		},
		{
			name:    "the generic variable, for traces",
			signal:  "TRACES",
			env:     map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "grpc"},
			wantVar: "OTEL_EXPORTER_OTLP_PROTOCOL",
		},
		{
			name:    "the generic variable, for metrics",
			signal:  "METRICS",
			env:     map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "grpc"},
			wantVar: "OTEL_EXPORTER_OTLP_PROTOCOL",
		},
		{
			name:   "the traces variable wins over the generic one",
			signal: "TRACES",
			env: map[string]string{
				"OTEL_EXPORTER_OTLP_PROTOCOL":        "http/protobuf",
				"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL": "grpc",
			},
			wantVar: "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL",
		},
		{
			name:   "the metrics variable wins over the generic one",
			signal: "METRICS",
			env: map[string]string{
				"OTEL_EXPORTER_OTLP_PROTOCOL":         "grpc",
				"OTEL_EXPORTER_OTLP_METRICS_PROTOCOL": "http/protobuf",
			},
		},
		{
			name:   "another signal's variable doesn't apply",
			signal: "METRICS",
			env:    map[string]string{"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL": "grpc"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			err := telemetry.CheckProtocol(tt.signal, httpProtocols)

			if tt.wantVar == "" {
				require.NoError(t, err)

				return
			}

			require.ErrorIs(t, err, telemetry.ErrUnsupportedProtocol)
			assert.Contains(t, err.Error(), tt.wantVar+` is "grpc", and the exporter speaks http/protobuf, http/json`)
		})
	}
}
