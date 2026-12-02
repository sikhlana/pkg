package clientip_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/realclientip/realclientip-go/ranges"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpserver/clientip"
)

// cloudflareEdge is an address inside Cloudflare's published ranges.
const cloudflareEdge = "172.68.1.1"

// request returns a request from remoteAddr carrying xff, one X-Forwarded-For line per element.
func request(t *testing.T, remoteAddr string, xff ...string) *http.Request {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	req.RemoteAddr = remoteAddr

	for _, line := range xff {
		req.Header.Add("X-Forwarded-For", line)
	}

	return req
}

// resolver returns a Resolver trusting p.
func resolver(t *testing.T, p clientip.TrustedProxies) clientip.Resolver {
	t.Helper()

	r, err := clientip.New(p)
	require.NoError(t, err)

	return r
}

// privateAddresses returns n distinct addresses inside 10.0.0.0/8.
func privateAddresses(n int) []string {
	addrs := make([]string, n)

	for i := range addrs {
		addrs[i] = fmt.Sprintf("10.9.0.%d", i+1)
	}

	return addrs
}

func TestResolverClientIP(t *testing.T) {
	t.Parallel()

	cloudflare := clientip.TrustedProxies{Cloudflare: true}
	private := clientip.TrustedProxies{Private: true}

	tests := []struct {
		name       string
		proxies    clientip.TrustedProxies
		remoteAddr string
		xff        []string
		want       string
	}{
		{
			name:       "behind a trusted proxy chain",
			proxies:    cloudflare,
			remoteAddr: cloudflareEdge + ":443",
			xff:        []string{"6.6.6.6, 203.0.113.7, 172.68.1.1"},
			want:       "203.0.113.7",
		},
		{
			name:       "a forged header on an untrusting server",
			remoteAddr: "10.0.0.5:51000",
			xff:        []string{"203.0.113.9"},
			want:       "10.0.0.5",
		},
		{
			name:       "a forged header from an untrusted peer",
			proxies:    cloudflare,
			remoteAddr: "198.51.100.4:443",
			xff:        []string{"203.0.113.7"},
			want:       "198.51.100.4",
		},
		{
			name:       "behind Cloudflare, a translating load balancer and an ingress",
			proxies:    clientip.TrustedProxies{Cloudflare: true, Private: true},
			remoteAddr: "10.42.0.15:8080",
			xff:        []string{"203.0.113.7, 10.1.2.3"},
			want:       "203.0.113.7",
		},
		{
			name:       "every entry trusted",
			proxies:    private,
			remoteAddr: "10.0.0.5:51000",
			xff:        []string{"10.0.0.7, 192.168.1.2"},
			want:       "10.0.0.5",
		},
		{
			name:       "no forwarding header",
			proxies:    cloudflare,
			remoteAddr: "198.51.100.4:443",
			want:       "198.51.100.4",
		},
		{
			name:       "no forwarding header from a trusted peer",
			proxies:    cloudflare,
			remoteAddr: cloudflareEdge + ":443",
			want:       cloudflareEdge,
		},
		{
			name:       "an unparseable entry where the client should be",
			proxies:    cloudflare,
			remoteAddr: cloudflareEdge + ":443",
			xff:        []string{"203.0.113.7, garbage"},
			want:       cloudflareEdge,
		},
		{
			name:       "a header split across lines",
			proxies:    cloudflare,
			remoteAddr: cloudflareEdge + ":443",
			xff:        []string{"6.6.6.6", "203.0.113.7"},
			want:       "203.0.113.7",
		},
		{
			name:       "a trusted IPv6 peer",
			proxies:    cloudflare,
			remoteAddr: "[2606:4700::1]:443",
			xff:        []string{"203.0.113.7"},
			want:       "203.0.113.7",
		},
		{
			name:       "an untrusted IPv6 peer",
			proxies:    cloudflare,
			remoteAddr: "[2001:db8::1]:443",
			xff:        []string{"203.0.113.7"},
			want:       "2001:db8::1",
		},
		{
			name:       "an IPv6 peer trusted through additional",
			proxies:    clientip.TrustedProxies{Additional: []string{"2001:db8::/32"}},
			remoteAddr: "[2001:db8::1]:443",
			xff:        []string{"203.0.113.7"},
			want:       "203.0.113.7",
		},
		{
			name:       "20 trusted entries after the client fall back",
			proxies:    private,
			remoteAddr: "10.0.0.5:51000",
			xff:        []string{strings.Join(append([]string{"203.0.113.7"}, privateAddresses(20)...), ", ")},
			want:       "10.0.0.5",
		},
		{
			name:       "19 trusted entries after the client resolve it",
			proxies:    private,
			remoteAddr: "10.0.0.5:51000",
			xff:        []string{strings.Join(append([]string{"203.0.113.7"}, privateAddresses(19)...), ", ")},
			want:       "203.0.113.7",
		},
		{
			name:       "the bound counts entries across lines",
			proxies:    private,
			remoteAddr: "10.0.0.5:51000",
			xff: []string{
				strings.Join(append([]string{"203.0.113.7"}, privateAddresses(20)[:10]...), ", "),
				strings.Join(privateAddresses(20)[10:], ", "),
			},
			want: "10.0.0.5",
		},
		{
			name:       "within the bound across lines",
			proxies:    private,
			remoteAddr: "10.0.0.5:51000",
			xff: []string{
				strings.Join(append([]string{"203.0.113.7"}, privateAddresses(19)[:10]...), ", "),
				strings.Join(privateAddresses(19)[10:], ", "),
			},
			want: "203.0.113.7",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := resolver(t, tt.proxies)

			assert.Equal(t, tt.want, r.ClientIP(request(t, tt.remoteAddr, tt.xff...)))
		})
	}
}

func TestResolverWithNothingTrusted(t *testing.T) {
	t.Parallel()

	resolvers := map[string]clientip.Resolver{
		"zero value":       {},
		"New with nothing": resolver(t, clientip.TrustedProxies{}),
	}

	for name, r := range resolvers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, "127.0.0.1", r.ClientIP(request(t, "127.0.0.1:8080", "203.0.113.7")))
			assert.Equal(t, "2001:db8::1", r.ClientIP(request(t, "[2001:db8::1]:443", "203.0.113.7")))
		})
	}
}

func TestEachSwitchTrustsItsRanges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		proxies   clientip.TrustedProxies
		trusted   []string
		untrusted []string
	}{
		{
			name:      "cloudflare",
			proxies:   clientip.TrustedProxies{Cloudflare: true},
			trusted:   []string{"172.68.1.1:443", "104.16.0.1:443", "[2606:4700::1]:443"},
			untrusted: []string{"10.0.0.1:1", "127.0.0.1:1", "[2001:db8::1]:1"},
		},
		{
			name:      "loopback",
			proxies:   clientip.TrustedProxies{Loopback: true},
			trusted:   []string{"127.0.0.1:1", "127.255.255.254:1", "[::1]:1"},
			untrusted: []string{"10.0.0.1:1", "169.254.1.1:1", "[::2]:1"},
		},
		{
			name:      "link-local",
			proxies:   clientip.TrustedProxies{LinkLocal: true},
			trusted:   []string{"169.254.1.1:1", "[fe80::1]:1", "[fe80::1%eth0]:1"},
			untrusted: []string{"127.0.0.1:1", "10.0.0.1:1", "[fd00::1]:1"},
		},
		{
			name:      "private",
			proxies:   clientip.TrustedProxies{Private: true},
			trusted:   []string{"10.1.2.3:1", "172.16.0.1:1", "172.31.255.254:1", "192.168.1.1:1", "[fd00::1]:1"},
			untrusted: []string{"172.32.0.1:1", "127.0.0.1:1", "169.254.1.1:1", "[fe80::1]:1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := resolver(t, tt.proxies)

			for _, addr := range tt.trusted {
				assert.Equal(t, "203.0.113.7", r.ClientIP(request(t, addr, "203.0.113.7")), addr)
			}

			for _, addr := range tt.untrusted {
				assert.NotEqual(t, "203.0.113.7", r.ClientIP(request(t, addr, "203.0.113.7")), addr)
			}
		})
	}
}

func TestNewRejectsABadAdditionalEntry(t *testing.T) {
	t.Parallel()

	entries := []string{"proxy.internal", "", "10.0.0.0/33", "fe80::1%eth0"}

	for _, entry := range entries {
		t.Run(entry, func(t *testing.T) {
			t.Parallel()

			_, err := clientip.New(clientip.TrustedProxies{Additional: []string{"10.0.0.0/8", entry}})

			require.ErrorIs(t, err, clientip.ErrInvalidTrustedProxy)
			assert.Contains(t, err.Error(), "additional[1]")
		})
	}
}

// TestNewCopiesCloudflaresRanges replaces realclientip's exported list after New. It doesn't run in parallel, so no
// other test sees the replaced list: Go resumes parallel tests only once every sequential one has finished.
func TestNewCopiesCloudflaresRanges(t *testing.T) {
	r := resolver(t, clientip.TrustedProxies{Cloudflare: true})

	original := slices.Clone(ranges.Cloudflare)

	t.Cleanup(func() { copy(ranges.Cloudflare, original) })

	for i := range ranges.Cloudflare {
		ranges.Cloudflare[i] = "192.0.2.0/24"
	}

	edge := request(t, cloudflareEdge+":443", "203.0.113.7")

	assert.Equal(t, "203.0.113.7", r.ClientIP(edge))
	assert.Equal(t, cloudflareEdge, resolver(t, clientip.TrustedProxies{Cloudflare: true}).ClientIP(edge))
}
