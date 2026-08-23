package proxy

import (
	"context"
	"net/netip"
	"testing"
)

func TestIsPublicAddr(t *testing.T) {
	for _, tc := range []struct {
		addr string
		want bool
	}{
		{"8.8.8.8", true},
		{"2606:4700:4700::1111", true},
		{"127.0.0.1", false},
		{"::1", false},
		{"10.0.0.1", false},
		{"172.16.0.1", false},
		{"192.168.1.1", false},
		{"169.254.169.254", false},
		{"0.1.2.3", false},
		{"100.64.0.1", false},
		{"192.0.2.1", false},
		{"192.88.99.2", false},
		{"198.18.0.1", false},
		{"198.51.100.1", false},
		{"203.0.113.1", false},
		{"240.0.0.1", false},
		{"255.255.255.254", false},
		{"64:ff9b:1::1", false},
		{"100::1", false},
		{"100::ffff:ffff", false},
		{"100:0:0:1::1", false},
		{"2001::1", false},
		{"2001:2::1", false},
		{"2001:10::1", false},
		{"2001:1f::1", false},
		{"2001:db8::1", false},
		{"2002::1", false},
		{"3fff::1", false},
		{"5f00::1", false},
		{"5f00::ffff", false},
		{"fc00::1", false},
	} {
		t.Run(tc.addr, func(t *testing.T) {
			if got := isPublicAddr(netip.MustParseAddr(tc.addr)); got != tc.want {
				t.Errorf("isPublicAddr(%s) = %v, want %v", tc.addr, got, tc.want)
			}
		})
	}
}

func TestSafeTransportRejectsPrivateAndMixedDNSResults(t *testing.T) {
	for _, tc := range []struct {
		name  string
		addrs []string
	}{
		{"loopback", []string{"127.0.0.1"}},
		{"metadata", []string{"169.254.169.254"}},
		{"private", []string{"10.0.0.1"}},
		{"mixed", []string{"8.8.8.8", "127.0.0.1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := newSafeTransport(func(context.Context, string) ([]netip.Addr, error) {
				addresses := make([]netip.Addr, 0, len(tc.addrs))
				for _, raw := range tc.addrs {
					addresses = append(addresses, netip.MustParseAddr(raw))
				}
				return addresses, nil
			})
			if _, err := transport.DialContext(context.Background(), "tcp", "example.test:443"); err == nil {
				t.Fatal("DialContext allowed a non-public DNS result")
			}
		})
	}
}

func TestSafeTransportRejectsNonHTTPSPortBeforeDNS(t *testing.T) {
	called := false
	transport := newSafeTransport(func(context.Context, string) ([]netip.Addr, error) {
		called = true
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	})
	if _, err := transport.DialContext(context.Background(), "tcp", "example.test:80"); err == nil {
		t.Fatal("DialContext allowed port 80")
	}
	if called {
		t.Fatal("DNS lookup ran for a blocked port")
	}
}
