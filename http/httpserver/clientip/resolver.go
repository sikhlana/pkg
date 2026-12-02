package clientip

import (
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"

	"github.com/realclientip/realclientip-go"
	"github.com/realclientip/realclientip-go/ranges"
)

const (
	headerXForwardedFor = "X-Forwarded-For"

	// maxForwardedEntries bounds the X-Forwarded-For entries a Resolver parses. realclientip allocates for each one, so
	// without it a forged header near net/http's size limit would cost milliseconds and megabytes per call.
	maxForwardedEntries = 20
)

// Resolver resolves client IPs through a set of trusted proxies. The zero Resolver trusts nothing, so it resolves
// every request to its remote address. A Resolver is immutable and safe for concurrent use.
type Resolver struct {
	trusted   []net.IPNet
	forwarded realclientip.RightmostTrustedRangeStrategy
}

// New returns a Resolver trusting the proxies p lists. Cloudflare's ranges are copied from realclientip's list when
// New is called. It returns ErrInvalidTrustedProxy for an Additional entry that is neither an IP address nor a CIDR
// range.
func New(p TrustedProxies) (Resolver, error) {
	var builtin []string

	if p.Cloudflare {
		builtin = append(builtin, ranges.Cloudflare...)
	}

	if p.Loopback {
		builtin = append(builtin, "127.0.0.0/8", "::1/128")
	}

	if p.LinkLocal {
		builtin = append(builtin, "169.254.0.0/16", "fe80::/10")
	}

	if p.Private {
		builtin = append(builtin, "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7")
	}

	// The built-in ranges are literals and realclientip's own list, so a parse failure is a bug, not bad input.
	trusted, err := realclientip.AddressesAndRangesToIPNets(builtin...)
	if err != nil {
		panic("clientip: New: parsing built-in ranges: " + err.Error())
	}

	for i, entry := range p.Additional {
		nets, parseErr := realclientip.AddressesAndRangesToIPNets(entry)
		if parseErr != nil {
			return Resolver{}, fmt.Errorf("%w: additional[%d]: %w", ErrInvalidTrustedProxy, i, parseErr)
		}

		trusted = append(trusted, nets...)
	}

	if len(trusted) == 0 {
		return Resolver{}, nil
	}

	// It fails only for a header other than X-Forwarded-For or Forwarded.
	forwarded, err := realclientip.NewRightmostTrustedRangeStrategy(headerXForwardedFor, trusted)
	if err != nil {
		panic("clientip: New: building the X-Forwarded-For strategy: " + err.Error())
	}

	return Resolver{trusted: trusted, forwarded: forwarded}, nil
}

// ClientIP returns req's client IP. When req's remote address is trusted, that's the rightmost of the last 20
// X-Forwarded-For entries, across every line, that isn't trusted. Otherwise, or when the header is missing, every
// entry it looks at is trusted, or the rightmost untrusted one doesn't parse, it's the remote address without its
// port.
func (r Resolver) ClientIP(req *http.Request) string {
	remote := realclientip.RemoteAddrStrategy{}.ClientIP(nil, req.RemoteAddr)

	if !r.trusts(remote) {
		return remote
	}

	if ip := r.forwarded.ClientIP(lastForwarded(req.Header), ""); ip != "" {
		return ip
	}

	return remote
}

// trusts reports whether addr, an IP address with an optional zone, falls inside the trusted ranges. It checks the
// same ranges the X-Forwarded-For walk does, so the two can't disagree.
func (r Resolver) trusts(addr string) bool {
	ip, err := realclientip.ParseIPAddr(addr)
	if err != nil {
		return false
	}

	return slices.ContainsFunc(r.trusted, func(n net.IPNet) bool { return n.Contains(ip.IP) })
}

// lastForwarded returns h when its X-Forwarded-For holds at most maxForwardedEntries entries across every line, and
// otherwise a header holding only the last maxForwardedEntries of them.
func lastForwarded(h http.Header) http.Header {
	lines := h.Values(headerXForwardedFor)
	count := 0

	for _, line := range lines {
		count += strings.Count(line, ",") + 1
	}

	if count <= maxForwardedEntries {
		return h
	}

	kept := make([]string, maxForwardedEntries)
	next := maxForwardedEntries

	for _, line := range slices.Backward(lines) {
		for next > 0 {
			comma := strings.LastIndexByte(line, ',')
			next--
			kept[next] = line[comma+1:]

			if comma < 0 {
				break
			}

			line = line[:comma]
		}

		if next == 0 {
			break
		}
	}

	return http.Header{headerXForwardedFor: {strings.Join(kept, ",")}}
}
