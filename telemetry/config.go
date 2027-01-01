package telemetry

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"

	"golang.org/x/net/http/httpguts"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// Config is the operator's OTLP export settings, shared by every signal. A field that's set is passed to the exporter
// and wins over the OTEL_EXPORTER_OTLP_* variables; a field that's empty leaves the exporter to read them.
type Config struct {
	// Endpoint is the collector's base URL, such as http://collector:4318. The HTTP exporters append their signal's
	// path: /v1/traces for spans, /v1/metrics for metrics. Its scheme picks plaintext (http) or TLS (https).
	Endpoint string `mapstructure:"endpoint"`

	// Headers are sent with every export request.
	Headers map[string]string `mapstructure:"headers"`

	// TLS verifies the collector and presents a client key pair, re-reading both as they rotate. Enabling it needs an
	// https Endpoint. TLSConfig builds what an exporter dials with from it.
	TLS tlsconfig.ClientConfig `mapstructure:"tls"`
}

// Validate returns every problem with the Config, joined: ErrInvalidEndpoint, ErrInvalidHeaderName,
// ErrInvalidHeaderValue, ErrTLSWithoutHTTPS and the TLS settings' own errors, each under its config key. An empty
// Config is valid.
func (c Config) Validate() error {
	var errs []error

	if c.Endpoint != "" && !httpURL(c.Endpoint) {
		errs = append(errs, &configvalidator.Error{Key: "endpoint", Err: ErrInvalidEndpoint})
	}

	for _, name := range slices.Sorted(maps.Keys(c.Headers)) {
		switch {
		case !httpguts.ValidHeaderFieldName(name):
			errs = append(
				errs,
				&configvalidator.Error{Key: "headers", Err: fmt.Errorf("%w: %q", ErrInvalidHeaderName, name)},
			)
		case !httpguts.ValidHeaderFieldValue(c.Headers[name]):
			errs = append(
				errs,
				&configvalidator.Error{Key: "headers", Err: fmt.Errorf("%w: %q", ErrInvalidHeaderValue, name)},
			)
		}
	}

	if c.TLS.Enabled && !c.https() {
		errs = append(errs, &configvalidator.Error{Key: "tls", Err: ErrTLSWithoutHTTPS})
	}

	errs = append(errs, configvalidator.ValidateField(&c, &c.TLS))

	return errors.Join(errs...)
}

// Enabled reports whether signal, such as TRACES, exports. It doesn't when OTEL_SDK_DISABLED is true, or
// OTEL_<signal>_EXPORTER is none, both compared case-insensitively. Otherwise it does when Endpoint is set, or
// OTEL_EXPORTER_OTLP_ENDPOINT or the signal's own OTEL_EXPORTER_OTLP_<signal>_ENDPOINT is.
//
// OTEL_<signal>_EXPORTER is read as a comma-separated list, each entry trimmed and lowercased: none alone turns the
// signal off, and otherwise every entry must be otlp, or Enabled fails with ErrUnsupportedExporter. It fails with
// ErrInvalidEndpointVariable when the endpoint variable the exporter would read isn't an http or https URL with a host:
// the signal's own when it's set, the generic one otherwise, and neither when Endpoint wins over both. Both are
// trimmed, and a blank one counts as unset, as the SDK reads them.
func (c Config) Enabled(signal string) (bool, error) {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("OTEL_SDK_DISABLED")), "true") {
		return false, nil
	}

	exporterVar := "OTEL_" + signal + "_EXPORTER"
	exporters := envList(exporterVar)

	if slices.Equal(exporters, []string{"none"}) {
		return false, nil
	}

	if unsupported := slices.DeleteFunc(exporters, func(e string) bool { return e == "otlp" }); len(unsupported) > 0 {
		return false, fmt.Errorf(
			"%w: %s lists %s",
			ErrUnsupportedExporter,
			exporterVar,
			strings.Join(unsupported, ", "),
		)
	}

	if c.Endpoint != "" {
		return true, nil
	}

	name, endpoint := otlpVariable(signal, "ENDPOINT")

	if endpoint == "" {
		return false, nil
	}

	if !httpURL(endpoint) {
		return false, fmt.Errorf("%w: %s", ErrInvalidEndpointVariable, name)
	}

	return true, nil
}

// EndpointURL returns Endpoint with path, a signal's path such as v1/traces or v1/metrics, joined onto it, so a
// trailing slash on Endpoint doesn't double up. It fails when Endpoint can't be parsed; call it only when Endpoint is
// set.
func (c Config) EndpointURL(path string) (string, error) {
	u, err := url.Parse(c.Endpoint)
	if err != nil {
		return "", fmt.Errorf("parsing endpoint: %w", err)
	}

	return u.JoinPath(path).String(), nil
}

// UseTLS reports whether an exporter should use the TLS settings: they're enabled and Endpoint is an https URL. An
// exporter checks this rather than TLS.Enabled alone, so a Config that skipped Validate still never sends TLS to a
// plaintext endpoint.
func (c Config) UseTLS() bool {
	return c.TLS.Enabled && c.https()
}

// TLSConfig returns the TLS configuration an exporter dials Endpoint with, once UseTLS reports that it should, or nil
// when the TLS settings are disabled. It's the one tlsconfig builds from TLS, logging through logger, except that a
// collector given as an IP address is verified against that address when TLS has a CA and no ServerName: crypto/tls
// hands tlsconfig no name for one, so every handshake would fail with tlsconfig.ErrNoServerName.
func (c Config) TLSConfig(logger *slog.Logger) (*tls.Config, error) {
	if u, err := url.Parse(c.Endpoint); err == nil && c.TLS.CA.IsSet() && c.TLS.ServerName == "" &&
		net.ParseIP(u.Hostname()) != nil {
		c.TLS.ServerName = u.Hostname()
	}

	return c.TLS.TLSConfig(logger)
}

// Plaintext reports whether Endpoint is set to an http URL. An exporter then turns off TLS explicitly, so TLS settings
// it would load from OTEL_EXPORTER_OTLP_CERTIFICATE and its siblings can't override the Config.
func (c Config) Plaintext() bool {
	u, err := url.Parse(c.Endpoint)

	return c.Endpoint != "" && err == nil && u.Scheme == "http"
}

// otlpVariable returns the name and value of the variable signal's exporter reads setting, such as ENDPOINT, from:
// OTEL_EXPORTER_OTLP_<signal>_<setting>, or OTEL_EXPORTER_OTLP_<setting> when that one is blank. The value is trimmed, as
// the SDK trims it. Both are empty when neither is set.
func otlpVariable(signal, setting string) (string, string) {
	for _, name := range []string{"OTEL_EXPORTER_OTLP_" + signal + "_" + setting, "OTEL_EXPORTER_OTLP_" + setting} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return name, v
		}
	}

	return "", ""
}

// envList returns the comma-separated entries of the variable name, each trimmed and lowercased, without empty ones.
func envList(name string) []string {
	var out []string

	for entry := range strings.SplitSeq(os.Getenv(name), ",") {
		if e := strings.ToLower(strings.TrimSpace(entry)); e != "" {
			out = append(out, e)
		}
	}

	return out
}

// httpURL reports whether s is an http or https URL with a host. One with a port alone, such as http://:4318, has none,
// though its Host isn't empty: an exporter would connect to this machine.
func httpURL(s string) bool {
	u, err := url.Parse(s)

	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

// https reports whether Endpoint is an https URL.
func (c Config) https() bool {
	u, err := url.Parse(c.Endpoint)

	return err == nil && u.Scheme == "https"
}
