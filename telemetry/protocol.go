package telemetry

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// The OTLP protocols, as OTEL_EXPORTER_OTLP_PROTOCOL names them.
const (
	// ProtocolHTTPProtobuf is OTLP over HTTP with protobuf payloads, the HTTP exporters' default.
	ProtocolHTTPProtobuf = "http/protobuf"

	// ProtocolHTTPJSON is OTLP over HTTP with JSON payloads.
	ProtocolHTTPJSON = "http/json"

	// ProtocolGRPC is OTLP over gRPC.
	ProtocolGRPC = "grpc"
)

// CheckProtocol fails with ErrUnsupportedProtocol when OTEL_EXPORTER_OTLP_<signal>_PROTOCOL, or failing that
// OTEL_EXPORTER_OTLP_PROTOCOL, names a protocol outside protocols, compared trimmed and case-insensitively. signal is
// the signal's name as the variables spell it, such as TRACES or METRICS. Neither being set passes.
func CheckProtocol(signal string, protocols []string) error {
	for _, name := range []string{"OTEL_EXPORTER_OTLP_" + signal + "_PROTOCOL", "OTEL_EXPORTER_OTLP_PROTOCOL"} {
		v := strings.ToLower(strings.TrimSpace(os.Getenv(name)))

		if v == "" {
			continue
		}

		if slices.Contains(protocols, v) {
			return nil
		}

		return fmt.Errorf("%w: %s is %q, and the exporter speaks %s",
			ErrUnsupportedProtocol, name, v, strings.Join(protocols, ", "))
	}

	return nil
}
