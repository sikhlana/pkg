package configvalue_test

import (
	"bytes"
	"encoding"
	"fmt"
	"log/slog"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalue"
)

var (
	_ encoding.TextUnmarshaler = new(configvalue.Value[string])
	_ encoding.TextUnmarshaler = new(configvalue.File[string])
	_ slog.LogValuer           = configvalue.Value[string]{}
	_ slog.LogValuer           = configvalue.File[string]{}
	_ fmt.Stringer             = configvalue.Value[string]{}
	_ fmt.Stringer             = configvalue.File[string]{}
	_ fmt.GoStringer           = configvalue.Value[string]{}
	_ configvalue.Source       = configvalue.Value[string]{}
	_ configvalue.Source       = configvalue.File[string]{}
)

func TestValueUnmarshalTextFileURI(t *testing.T) {
	tests := []struct {
		name string
		text string
		path string
	}{
		{name: "full form", text: "file:///etc/tls/tls.crt", path: "/etc/tls/tls.crt"},
		{name: "minimal form", text: "file:/etc/tls/tls.crt", path: "/etc/tls/tls.crt"},
		{name: "localhost", text: "file://localhost/etc/x", path: "/etc/x"},
		{name: "percent-encoding", text: "file:///run/my%20secrets/db", path: "/run/my secrets/db"},
		{name: "uppercase scheme", text: "FILE:///etc/x", path: "/etc/x"},
		{name: "uppercase localhost", text: "file://LocalHost/etc/x", path: "/etc/x"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var v configvalue.String

			require.NoError(t, v.UnmarshalText([]byte(tt.text)))

			path, ok := v.Path()

			assert.True(t, ok)
			assert.Equal(t, tt.path, path)
			assert.True(t, v.IsSet())
		})
	}
}

func TestValueUnmarshalTextInvalidFileURI(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{name: "host", text: "file://etc/x"},
		{name: "relative path", text: "file:certs/tls.crt"},
		{name: "no path", text: "file:"},
		{name: "localhost without a path", text: "file://localhost"},
		{name: "query", text: "file:///a?watch=1"},
		{name: "empty query", text: "file:///a?"},
		{name: "fragment", text: "file:///a#f"},
		{name: "empty fragment", text: "file:///a#"},
		{name: "user info", text: "file://user@/a"},
		{name: "bad escape", text: "file:///a%zz"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var v configvalue.String

			err := v.UnmarshalText([]byte(tt.text))

			require.ErrorIs(t, err, configvalue.ErrInvalidFileURI)
			assert.NotContains(t, err.Error(), tt.text)
			assert.False(t, v.IsSet())
		})
	}
}

func TestValueUnmarshalTextLiteral(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{name: "plain", text: "hunter2"},
		{name: "another scheme", text: "https://example.com/token"},
		{name: "file without a colon", text: "file"},
		{name: "file inside", text: "a file:///x"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var v configvalue.String

			require.NoError(t, v.UnmarshalText([]byte(tt.text)))

			_, ok := v.Path()

			assert.False(t, ok)
			assert.True(t, v.IsSet())
			assert.Equal(t, tt.text, openValue(t, v))
		})
	}
}

func TestValueUnmarshalTextEmpty(t *testing.T) {
	v := configvalue.Literal("hunter2")

	require.NoError(t, v.UnmarshalText(nil))

	assert.False(t, v.IsSet())
	assert.Empty(t, v.String())
}

func TestValueUnmarshalTextBytes(t *testing.T) {
	var v configvalue.Value[[]byte]

	text := []byte("abc,def\n")

	require.NoError(t, v.UnmarshalText(text))

	text[0] = 'x'

	assert.Equal(t, []byte("abc,def\n"), openValue(t, v))
}

func TestValueUnmarshalTextTextDecoded(t *testing.T) {
	var v configvalue.Value[netip.Prefix]

	require.NoError(t, v.UnmarshalText([]byte("10.0.0.0/8")))

	assert.Equal(t, netip.MustParsePrefix("10.0.0.0/8"), openValue(t, v))
}

func TestValueUnmarshalTextBadLiteral(t *testing.T) {
	var v configvalue.Value[netip.Prefix]

	err := v.UnmarshalText([]byte("hunter2"))

	require.ErrorIs(t, err, configvalue.ErrInvalidValue)
	assert.Contains(t, err.Error(), "netip.Prefix")
	assert.NotContains(t, err.Error(), "hunter2")
	assert.False(t, v.IsSet())
}

func TestValueUnmarshalTextUnsupportedType(t *testing.T) {
	var v configvalue.Value[struct{ A int }]

	err := v.UnmarshalText([]byte("hunter2"))

	require.ErrorIs(t, err, configvalue.ErrUnsupportedType)
	assert.Contains(t, err.Error(), "struct { A int }")
	assert.NotContains(t, err.Error(), "hunter2")
}

func TestValueRedaction(t *testing.T) {
	var buf bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&buf, nil))
	literal := configvalue.Literal("hunter2")

	var decoded configvalue.String

	require.NoError(t, decoded.UnmarshalText([]byte("hunter2")))

	for _, v := range []configvalue.String{literal, decoded} {
		assert.Equal(t, "[redacted]", v.String())
		assert.NotContains(t, fmt.Sprintf("%v %+v %s", v, v, v), "hunter2")

		logger.Info("config", slog.Any("password", v))
	}

	assert.NotContains(t, buf.String(), "hunter2")
	assert.Contains(t, buf.String(), "password=[redacted]")
}

// client keeps its secrets in unexported fields, where fmt calls none of their methods.
type client struct {
	password configvalue.String
	key      configvalue.Bytes
}

func TestValueNeverPrintsItsLiteral(t *testing.T) {
	var decoded client

	require.NoError(t, decoded.password.UnmarshalText([]byte("hunter2")))
	require.NoError(t, decoded.key.UnmarshalText([]byte("hunter2")))

	built := client{password: configvalue.Literal("hunter2"), key: configvalue.Literal([]byte("hunter2"))}

	// The literal as text, and the start of its bytes as each verb prints them.
	leaks := []string{"hunter2", "104 117 110", "0x68, 0x75, 0x6e", "68756e", "68 75 6e", "150 165 156"}

	for _, c := range []client{decoded, built} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%d", "%x", "% x", "%o", "%t", "%g", "%p"} {
			for _, printed := range []any{c.password, c.key, &c.password, c, &c, []client{c}} {
				out := fmt.Sprintf(verb, printed)

				for _, leak := range leaks {
					assert.NotContains(t, out, leak, "%s of %T", verb, printed)
				}
			}
		}

		var buf bytes.Buffer

		slog.New(slog.NewTextHandler(&buf, nil)).Info("started", slog.Any("client", c))

		for _, leak := range leaks {
			assert.NotContains(t, buf.String(), leak)
		}
	}

	assert.Equal(t, "[redacted]", fmt.Sprintf("%#v", decoded.password))
}

func TestValuesDecodedFromTheSameTextAreDeeplyEqual(t *testing.T) {
	var first, second, other configvalue.String

	require.NoError(t, first.UnmarshalText([]byte("hunter2")))
	require.NoError(t, second.UnmarshalText([]byte("hunter2")))
	require.NoError(t, other.UnmarshalText([]byte("hunter3")))

	assert.Equal(t, first, second)
	assert.NotEqual(t, first, other)
}

func TestValueFilePathPrinted(t *testing.T) {
	var buf bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&buf, nil))

	var v configvalue.String

	require.NoError(t, v.UnmarshalText([]byte("file:///run/secrets/db")))

	assert.Equal(t, "/run/secrets/db", v.String())
	assert.Equal(t, "/run/secrets/db", fmt.Sprintf("%#v", v))

	logger.Info("config", slog.Any("password", v))

	assert.Contains(t, buf.String(), "password=/run/secrets/db")
}

func TestValueUnset(t *testing.T) {
	var v configvalue.String

	_, ok := v.Path()

	assert.False(t, v.IsSet())
	assert.False(t, ok)
	assert.Empty(t, v.String())
}

func TestFileUnmarshalText(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{name: "absolute path", text: "/etc/tls/tls.crt"},
		{name: "relative path", text: "certs/tls.crt"},
		{name: "text that looks like a URI", text: "file:///etc/tls/tls.crt"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var f configvalue.File[[]byte]

			require.NoError(t, f.UnmarshalText([]byte(tt.text)))

			assert.True(t, f.IsSet())
			assert.Equal(t, tt.text, f.Path())
			assert.Equal(t, tt.text, f.String())
		})
	}
}

func TestFileUnmarshalTextEmpty(t *testing.T) {
	f := configvalue.FromPath[string]("/etc/x")

	require.NoError(t, f.UnmarshalText(nil))

	assert.False(t, f.IsSet())
}

func TestFileLogValue(t *testing.T) {
	var buf bytes.Buffer

	slog.New(slog.NewTextHandler(&buf, nil)).Info("config", slog.Any("cert_file", configvalue.FromPath[[]byte]("/a")))

	assert.Contains(t, buf.String(), "cert_file=/a")
}

func TestValueNumbers(t *testing.T) {
	var i configvalue.Int

	require.NoError(t, i.UnmarshalText([]byte("-42")))
	assert.Equal(t, -42, openValue(t, i))

	var f configvalue.Float

	require.NoError(t, f.UnmarshalText([]byte("0.25")))
	assert.InDelta(t, 0.25, openValue(t, f), 0)

	var b configvalue.Bytes

	require.NoError(t, b.UnmarshalText([]byte("a,b")))
	assert.Equal(t, []byte("a,b"), openValue(t, b))
}

func TestValueBadNumbers(t *testing.T) {
	var i configvalue.Int

	err := i.UnmarshalText([]byte("hunter2"))

	require.ErrorIs(t, err, configvalue.ErrInvalidValue)
	assert.Contains(t, err.Error(), "int")
	assert.NotContains(t, err.Error(), "hunter2")

	var f configvalue.Float

	err = f.UnmarshalText([]byte("1.5x"))

	require.ErrorIs(t, err, configvalue.ErrInvalidValue)
	assert.Contains(t, err.Error(), "float64")
	assert.NotContains(t, err.Error(), "1.5x")
}
