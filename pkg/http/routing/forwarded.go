package routing

import (
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/wufe/polo/pkg/logging"
)

// privateRanges are trusted when global.trusted_proxies is not set: a proxy on this host,
// in a container or on the local network (the same set as Caddy's private_ranges)
var privateRanges = []string{"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"}

// trustedProxies reads global.trusted_proxies: CIDRs, single addresses and private_ranges.
// Entries that are none of those are skipped, with a warning.
func trustedProxies(entries []string, log logging.Logger) []netip.Prefix {
	if entries == nil {
		entries = []string{"private_ranges"}
	}
	prefixes := []netip.Prefix{}
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "private_ranges" {
			for _, cidr := range privateRanges {
				prefixes = append(prefixes, netip.MustParsePrefix(cidr))
			}
			continue
		}
		if prefix, err := netip.ParsePrefix(entry); err == nil {
			prefixes = append(prefixes, prefix.Masked())
			continue
		}
		if addr, err := netip.ParseAddr(entry); err == nil {
			prefixes = append(prefixes, netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen()))
			continue
		}
		if log != nil {
			log.Warnf("global.trusted_proxies: %q is not an address, a CIDR or private_ranges (skipped)", entry)
		}
	}
	return prefixes
}

// isTrusted tells whether the request comes straight from a trusted proxy
func isTrusted(remoteAddr string, trusted []netip.Prefix) bool {
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, prefix := range trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// ClientAddress is the address of who sent the request: from X-Forwarded-For when a trusted
// proxy sent it (the last address in it that is not a trusted proxy: the ones before it, the
// client could have written), else the connection's
func (h *Handler) ClientAddress(r *http.Request) string {
	address := r.RemoteAddr
	if host, _, err := net.SplitHostPort(address); err == nil {
		address = host
	}
	if !isTrusted(r.RemoteAddr, h.trusted) {
		return address
	}
	forwarded := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(forwarded) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(forwarded[i])
		if hop == "" {
			continue
		}
		address = hop
		if !isTrusted(hop, h.trusted) {
			break
		}
	}
	return address
}

// setForwardedHeaders tells the session where the request comes from, as reverse proxies do:
// the X-Forwarded-* headers set by a trusted proxy in front of Polo are kept (and completed),
// those sent by anybody else are replaced by what Polo sees. The proxy then appends the
// address of the client to X-Forwarded-For (httputil). The headers of the configuration
// are applied afterwards, so they still win.
func setForwardedHeaders(r *http.Request, trusted []netip.Prefix) {
	if !isTrusted(r.RemoteAddr, trusted) {
		r.Header.Del("X-Forwarded-For")
		r.Header.Del("X-Forwarded-Host")
		r.Header.Del("X-Forwarded-Proto")
	}
	if r.Header.Get("X-Forwarded-Host") == "" {
		r.Header.Set("X-Forwarded-Host", r.Host)
	}
	if r.Header.Get("X-Forwarded-Proto") == "" {
		proto := "http"
		if r.TLS != nil {
			proto = "https"
		}
		r.Header.Set("X-Forwarded-Proto", proto)
	}
}
