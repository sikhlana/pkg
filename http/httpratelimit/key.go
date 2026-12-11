package httpratelimit

import (
	"context"
	"net/http"
	"net/netip"

	"go.saifmahmud.name/pkg/http/httpserver/clientip"
)

// ipv6Block is the prefix length an IPv6 client's addresses are grouped by: one site's or one host's block.
const ipv6Block = 64

// KeyFunc returns the key of the bucket a request takes a token from, so requests with the same key share a bucket.
// An empty key leaves the request unlimited. It gets the request's context, which auth middleware may have put the
// user in, and the request.
type KeyFunc func(ctx context.Context, r *http.Request) string

// ByClientIP keys a request by its client IP, resolved through the server's trusted proxies by httpserver's clientip
// package. An IPv4-mapped IPv6 address counts as its IPv4 address, an IPv6 address counts as its /64, so one client
// can't rotate addresses within its own block, and an address that doesn't parse is used as it is. A remote address
// clientip can't resolve, such as a Unix socket's, gives an empty key, leaving the request unlimited.
func ByClientIP(_ context.Context, r *http.Request) string {
	ip := clientip.FromRequest(r)

	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}

	addr = addr.Unmap()

	if addr.Is4() {
		return addr.String()
	}

	block, err := addr.WithZone("").Prefix(ipv6Block)
	if err != nil {
		return ip
	}

	return block.String()
}
