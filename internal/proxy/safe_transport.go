package proxy

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

const httpsPort = "443"

type lookupIPFunc func(context.Context, string) ([]netip.Addr, error)

// newSafeTransport resolves every upstream at dial time and dials the vetted
// IP directly. That prevents a hostname from resolving to a public address at
// validation time and a private address later through DNS rebinding.
func newSafeTransport(lookup lookupIPFunc) *http.Transport {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 100,
		IdleConnTimeout:     90 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, fmt.Errorf("invalid upstream address: %w", err)
			}
			if port != httpsPort {
				return nil, fmt.Errorf("blocked upstream port %q: only HTTPS is allowed", port)
			}

			addresses, err := lookup(ctx, strings.TrimSuffix(host, "."))
			if err != nil {
				return nil, fmt.Errorf("resolve upstream host: %w", err)
			}
			if len(addresses) == 0 {
				return nil, fmt.Errorf("upstream host resolved to no addresses")
			}
			for _, addr := range addresses {
				if !isPublicAddr(addr) {
					return nil, fmt.Errorf("blocked non-public upstream address %s", addr)
				}
			}

			// Do not pass the hostname to the dialer: that would permit a second,
			// unvalidated DNS lookup after the safety check.
			return dialer.DialContext(ctx, network, net.JoinHostPort(addresses[0].String(), port))
		},
	}
}

func lookupNetIP(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

func isPublicAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	// IANA special-purpose prefixes that are not globally reachable. Keep this
	// explicit policy alongside the netip predicates above: some are considered
	// global-unicast by netip even though they must not be proxy destinations.
	for _, prefix := range []netip.Prefix{
		// IPv4: this network, shared space, protocol assignments, deprecated
		// relays, documentation, benchmarking, reserved, and broadcast space.
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		// IPv6: non-global translation, discard, protocol, benchmarking,
		// deprecated/experimental, documentation, and SRv6-only space.
		netip.MustParsePrefix("64:ff9b:1::/48"),
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("100:0:0:1::/64"),
		netip.MustParsePrefix("2001::/23"),
		netip.MustParsePrefix("2001:2::/48"),
		netip.MustParsePrefix("2001:10::/28"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("3fff::/20"),
		netip.MustParsePrefix("5f00::/16"),
	} {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}
