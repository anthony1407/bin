package server

import (
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
)

// RealIP replaces the request's RemoteAddr with the client's address when the
// connection comes from a trusted reverse proxy (BIN_TRUSTED_PROXIES), so the
// audit log, sign-in rate limits, dropzone records and the access log all see
// the person, not the proxy.
//
// The client is the right-most X-Forwarded-For entry that is not itself a
// trusted proxy (entries further left can be forged by the client), or
// X-Real-IP when there is no X-Forwarded-For. Headers from any other source
// are ignored: anyone can send them. With no trusted proxies, RealIP does
// nothing.
func RealIP(trusted []netip.Prefix, next http.Handler) http.Handler {
	if len(trusted) == 0 {
		return next
	}
	isTrusted := func(a netip.Addr) bool { return containsAddr(trusted, a) }
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, port, err := net.SplitHostPort(r.RemoteAddr)
		peer, perr := netip.ParseAddr(host)
		if err != nil || perr != nil || !isTrusted(peer) {
			next.ServeHTTP(w, r)
			return
		}
		client := ""
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			hops := strings.Split(strings.Join(xff, ","), ",")
			for i := len(hops) - 1; i >= 0; i-- {
				a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
				if err != nil {
					break // a malformed hop: trust nothing further left
				}
				client = a.Unmap().String()
				if !isTrusted(a) {
					break
				}
			}
		} else if a, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("X-Real-IP"))); err == nil {
			client = a.Unmap().String()
		}
		if client != "" {
			r = r.Clone(r.Context())
			r.RemoteAddr = net.JoinHostPort(client, port)
		}
		next.ServeHTTP(w, r)
	})
}

func containsAddr(prefixes []netip.Prefix, a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range prefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// WarnUntrustedProxy returns a middleware that logs once when requests seem to
// come through a reverse proxy missing from trusted: they carry
// X-Forwarded-For and arrive from a private address. All its clients then
// share one address, in the audit log and in the limits on failed sign-ins.
func WarnUntrustedProxy(log *slog.Logger, trusted []netip.Prefix) func(http.Handler) http.Handler {
	var warned atomic.Bool
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !warned.Load() && r.Header.Get("X-Forwarded-For") != "" {
				host, _, _ := net.SplitHostPort(r.RemoteAddr)
				peer, err := netip.ParseAddr(host)
				peer = peer.Unmap()
				if err == nil && (peer.IsPrivate() || peer.IsLoopback()) && !containsAddr(trusted, peer) && warned.CompareAndSwap(false, true) {
					log.Warn("requests seem to come through a reverse proxy that is not trusted, so all its clients count as one address; "+
						"if it is yours, add it to BIN_TRUSTED_PROXIES", "proxy", peer.String())
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ClientNetwork returns what to count a client's failures under: its IPv4
// address, or the /64 network of its IPv6 one, since a single IPv6 client can
// use any address of its network.
func ClientNetwork(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if a = a.Unmap().WithZone(""); a.Is4() {
		return a.String()
	}
	p, _ := a.Prefix(64)
	return p.String()
}

// ParseTrustedProxies reads a comma or space separated list of IP addresses
// and CIDR ranges, e.g. "10.0.0.0/8, 172.16.0.0/12, ::1".
func ParseTrustedProxies(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		if strings.Contains(f, "/") {
			p, err := netip.ParsePrefix(f)
			if err != nil {
				return nil, err
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(f)
		if err != nil {
			return nil, err
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}
