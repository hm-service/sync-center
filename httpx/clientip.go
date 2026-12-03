package httpx

import (
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// ClientIP 只在直连对端位于可信代理内时采信转发头，否则用连接对端地址。
func ClientIP(r *http.Request, trusted []netip.Prefix) string {
	peer := remoteIP(r.RemoteAddr)
	if !trustedAddr(peer, trusted) {
		return peer.String()
	}
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		parts := strings.Split(forwarded, ",")
		for _, part := range slices.Backward(parts) {
			candidate, err := netip.ParseAddr(strings.TrimSpace(part))
			if err != nil {
				continue
			}
			if trustedAddr(candidate, trusted) {
				continue
			}
			return candidate.String()
		}
	}
	if real := strings.TrimSpace(r.Header.Get("X-Real-IP")); real != "" {
		if addr, err := netip.ParseAddr(real); err == nil {
			return addr.String()
		}
	}
	return peer.String()
}

// Trusted 报告直连对端是否位于可信代理内；只有这时才该采信转发头。
func Trusted(r *http.Request, trusted []netip.Prefix) bool {
	return trustedAddr(remoteIP(r.RemoteAddr), trusted)
}

func remoteIP(remoteAddr string) netip.Addr {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return addr
}

func trustedAddr(addr netip.Addr, prefixes []netip.Prefix) bool {
	if !addr.IsValid() {
		return false
	}
	for _, prefix := range prefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}
