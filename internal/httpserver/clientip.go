package httpserver

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ProxyResolver resolves the address of the client behind trusted reverse
// proxies. The result is for observability only (logs, ban tooling): it must
// never drive an authorization decision, since a trusted proxy's upstream
// entries remain declarative.
type ProxyResolver struct {
	trusted []netip.Prefix
}

// NewProxyResolver trusts X-Forwarded-For only from peers inside prefixes.
func NewProxyResolver(prefixes []netip.Prefix) *ProxyResolver {
	return &ProxyResolver{trusted: prefixes}
}

func (p *ProxyResolver) isTrusted(a netip.Addr) bool {
	for _, prefix := range p.trusted {
		if prefix.Contains(a) {
			return true
		}
	}
	return false
}

// ClientIP returns the client address for r. X-Forwarded-For is ignored
// unless the direct peer is trusted; then the chain is walked from the right,
// skipping trusted hops, and the first untrusted address is the client. A
// malformed entry stops the walk at the last valid hop, because everything to
// its left is unverifiable. It returns the zero Addr when RemoteAddr itself is
// unparseable.
func (p *ProxyResolver) ClientIP(r *http.Request) netip.Addr {
	peer := parseAddr(r.RemoteAddr)
	if !peer.IsValid() || !p.isTrusted(peer) {
		return peer
	}
	hops := forwardedFor(r.Header)
	client := peer
	for i := len(hops) - 1; i >= 0; i-- {
		hop := parseAddr(hops[i])
		if !hop.IsValid() {
			return client
		}
		client = hop
		if !p.isTrusted(hop) {
			return hop
		}
	}
	// Every hop is a trusted proxy: the leftmost one is the best we know.
	return client
}

// forwardedFor flattens every X-Forwarded-For header line, in order.
func forwardedFor(h http.Header) []string {
	var hops []string
	for _, line := range h.Values("X-Forwarded-For") {
		for _, item := range strings.Split(line, ",") {
			hops = append(hops, strings.TrimSpace(item))
		}
	}
	return hops
}

// parseAddr accepts "ip", "ip:port" and "[ipv6]:port", and unmaps
// IPv4-mapped IPv6 addresses so they compare equal to their IPv4 form.
func parseAddr(s string) netip.Addr {
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap()
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	a, err := netip.ParseAddr(strings.Trim(s, "[]"))
	if err != nil {
		return netip.Addr{}
	}
	return a.WithZone("").Unmap()
}

type clientIPKey struct{}

// ClientIPFromContext returns the resolved client address stored by the
// server, or the zero Addr outside a request.
func ClientIPFromContext(ctx context.Context) netip.Addr {
	a, _ := ctx.Value(clientIPKey{}).(netip.Addr)
	return a
}

func withClientIP(ctx context.Context, a netip.Addr) context.Context {
	return context.WithValue(ctx, clientIPKey{}, a)
}
