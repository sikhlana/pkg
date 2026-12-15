package httpserver_test

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestWithNameNamesAServerBuiltByHand(t *testing.T) {
	t.Parallel()

	pair := newAuthority(t).issue(t, t.TempDir())
	cfg := httpserver.Config{
		Host: "127.0.0.1",
		TLS:  tlsconfig.ServerConfig{Enabled: true, Cert: fileURI(pair.CertFile), Key: fileURI(pair.KeyFile)},
	}

	tests := []struct {
		name  string
		opts  []httpserver.Option
		want  string
		named bool
	}{
		{name: "named", opts: []httpserver.Option{httpserver.WithName("admin")}, want: "admin", named: true},
		{name: "unnamed"},
		{name: "empty name", opts: []httpserver.Option{httpserver.WithName("")}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := newRecorder()
			s := build(t, cfg, ok, slog.New(rec), tt.opts...)

			require.NoError(t, s.Listen(t.Context()))
			t.Cleanup(func() { _ = s.Close() })

			for _, message := range []string{"http server listening", "tls server key pair loaded"} {
				r, found := rec.find(message)
				require.True(t, found, message)

				name, named := r.Attrs["server"]
				assert.Equal(t, tt.named, named, message)
				assert.Equal(t, tt.want, name, message)
			}
		})
	}
}

func TestWithUnencryptedHTTP2ServesPriorKnowledgeHTTP2(t *testing.T) {
	t.Parallel()

	s := listening(t, httpserver.Config{}, answerProto, httpserver.WithUnencryptedHTTP2())

	ctx, cancel := context.WithCancel(t.Context())
	done := serving(ctx, s)

	proto, err := protoOf(t.Context(), priorKnowledge(), s.Addr())
	require.NoError(t, err)
	assert.Equal(t, "HTTP/2.0", proto)

	_, body := get(t, s.Addr())
	assert.Equal(t, "HTTP/1.1", body, "HTTP/1.1 is still served")

	cancel()
	require.NoError(t, waitFor(t, done))
}

func TestWithUnencryptedHTTP2ChangesNothingOverTLS(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)
	s := tlsServer(t, ca.issue(t, t.TempDir()), nil, httpserver.WithUnencryptedHTTP2())

	assert.Nil(t, httpserver.HTTPServer(t.Context(), s).Protocols, "net/http's default protocols")
	assert.Equal(t, "h2", handshake(t, s.Addr(), ca.clientConfig("h2", "http/1.1")).NegotiatedProtocol)
	assert.Equal(t, "http/1.1", handshake(t, s.Addr(), ca.clientConfig("http/1.1")).NegotiatedProtocol)
}

func TestANilOptionIsSkipped(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	p := httpserver.NewProvider(httpserver.ProviderParams{Logger: slog.New(rec)})

	s, err := p(httpserver.Config{Host: "127.0.0.1"}, ok, nil, httpserver.WithName("admin"))
	require.NoError(t, err)

	require.NoError(t, s.Listen(t.Context()))
	t.Cleanup(func() { _ = s.Close() })

	listening, found := rec.find("http server listening")
	require.True(t, found)
	assert.Equal(t, "admin", listening.Attrs["server"])
}
