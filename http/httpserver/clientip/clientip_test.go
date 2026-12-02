package clientip_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sikhlana/pkg/http/httpserver/clientip"
)

func TestFromRequestWithoutAResolver(t *testing.T) {
	t.Parallel()

	req := request(t, "192.0.2.1:1234", "203.0.113.7")

	assert.Equal(t, "192.0.2.1", clientip.FromRequest(req))
}

func TestFromRequestUsesTheContextsResolver(t *testing.T) {
	t.Parallel()

	r := resolver(t, clientip.TrustedProxies{Cloudflare: true})
	req := request(t, cloudflareEdge+":443", "203.0.113.7")

	assert.Equal(t, cloudflareEdge, clientip.FromRequest(req))

	req = req.WithContext(clientip.NewContext(req.Context(), r))

	assert.Equal(t, "203.0.113.7", clientip.FromRequest(req))
}
