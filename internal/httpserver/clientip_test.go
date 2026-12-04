package httpserver

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestClientIP(t *testing.T) {
	trusted := NewProxyResolver([]netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("fd00::/8"),
		netip.MustParsePrefix("192.0.2.10/32"),
	})
	tests := []struct {
		name     string
		resolver *ProxyResolver
		remote   string
		xff      []string
		want     string
	}{
		{"no proxies configured ignores the header", NewProxyResolver(nil), "203.0.113.5:4000", []string{"198.51.100.1"}, "203.0.113.5"},
		{"untrusted peer cannot spoof", trusted, "203.0.113.5:4000", []string{"198.51.100.1"}, "203.0.113.5"},
		{"trusted peer without header is the client", trusted, "10.1.2.3:4000", nil, "10.1.2.3"},
		{"single trusted proxy", trusted, "10.1.2.3:4000", []string{"198.51.100.1"}, "198.51.100.1"},
		{"spoofed leftmost entry is skipped", trusted, "10.1.2.3:4000", []string{"6.6.6.6, 198.51.100.1"}, "198.51.100.1"},
		{"chain of trusted proxies", trusted, "10.1.2.3:4000", []string{"198.51.100.1, 192.0.2.10, 10.9.9.9"}, "198.51.100.1"},
		{"multiple header lines are concatenated", trusted, "10.1.2.3:4000", []string{"198.51.100.1", "10.9.9.9"}, "198.51.100.1"},
		{"all hops trusted gives the leftmost", trusted, "10.1.2.3:4000", []string{"10.7.7.7, 10.8.8.8"}, "10.7.7.7"},
		{"malformed entry stops the walk", trusted, "10.1.2.3:4000", []string{"198.51.100.1, garbage, 10.9.9.9"}, "10.9.9.9"},
		{"malformed last entry keeps the peer", trusted, "10.1.2.3:4000", []string{"198.51.100.1, unknown"}, "10.1.2.3"},
		{"entry with port", trusted, "10.1.2.3:4000", []string{"198.51.100.1:5555"}, "198.51.100.1"},
		{"ipv6 peer and client", trusted, "[fd00::1]:4000", []string{"2001:db8::7"}, "2001:db8::7"},
		{"bracketed ipv6 entry", trusted, "[fd00::1]:4000", []string{"[2001:db8::7]:443"}, "2001:db8::7"},
		{"ipv4-mapped peer matches the ipv4 prefix", trusted, "[::ffff:10.1.2.3]:4000", []string{"198.51.100.1"}, "198.51.100.1"},
		{"ipv4-mapped client is unmapped", trusted, "10.1.2.3:4000", []string{"::ffff:198.51.100.1"}, "198.51.100.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tt.remote
			for _, v := range tt.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := tt.resolver.ClientIP(r); got.String() != tt.want {
				t.Errorf("ClientIP() = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestClientIPUnparseableRemote(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "@"
	if got := NewProxyResolver(nil).ClientIP(r); got.IsValid() {
		t.Errorf("ClientIP() = %s, want invalid", got)
	}
	if got := ClientIPAttr(netip.Addr{}).Value.String(); got != "unknown" {
		t.Errorf("ClientIPAttr(zero) = %q", got)
	}
}
