package telemetry

import (
	"fmt"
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

// Protocol returns the protocol the environment names for signal, as the variables spell it, such as TRACES or METRICS:
// OTEL_EXPORTER_OTLP_<signal>_PROTOCOL, or OTEL_EXPORTER_OTLP_PROTOCOL when that's blank, trimmed and lowercased, so it
// compares with the constants above. It's empty when neither is set. The SDK matches the exact spelling alone, so an
// exporter that speaks several protocols should be told which one by this.
func Protocol(signal string) string {
	_, v := otlpVariable(signal, "PROTOCOL")

	return strings.ToLower(v)
}

// CheckProtocol fails with ErrUnsupportedProtocol when the protocol the environment names for signal, as [Protocol]
// reads it, is outside protocols. None being named passes.
func CheckProtocol(signal string, protocols []string) error {
	name, v := otlpVariable(signal, "PROTOCOL")
	v = strings.ToLower(v)

	if v == "" || slices.Contains(protocols, v) {
		return nil
	}

	return fmt.Errorf("%w: %s is %q, and the exporter speaks %s",
		ErrUnsupportedProtocol, name, v, strings.Join(protocols, ", "))
}
