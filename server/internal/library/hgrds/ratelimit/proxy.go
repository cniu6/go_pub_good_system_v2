package ratelimit

import (
	"net"
	"strings"
	"sync"
)

var (
	effectiveTrustedMu          sync.RWMutex
	effectiveTrustedInitialized bool
	effectiveTrustedProxies     []string
)

// SetEffectiveTrustedProxies 发布当前生效的可信代理快照，供限速与日志/黑名单等基础设施共用。
func SetEffectiveTrustedProxies(proxies []string) {
	effectiveTrustedMu.Lock()
	defer effectiveTrustedMu.Unlock()
	effectiveTrustedInitialized = true
	effectiveTrustedProxies = append([]string{}, proxies...)
}

// EffectiveTrustedProxies 返回已发布的可信代理快照；第二个返回值为 false 表示运行时尚未初始化。
func EffectiveTrustedProxies() ([]string, bool) {
	effectiveTrustedMu.RLock()
	defer effectiveTrustedMu.RUnlock()
	if !effectiveTrustedInitialized {
		return nil, false
	}
	return append([]string{}, effectiveTrustedProxies...), true
}

// ResolveClientIP trusts forwarded hops only when the immediate peer belongs to a configured proxy range.
func ResolveClientIP(remoteIP, forwardedFor string, trustedProxies []string) string {
	remote := net.ParseIP(strings.TrimSpace(remoteIP))
	if remote == nil {
		return strings.TrimSpace(remoteIP)
	}
	trustedRanges := parseTrustedProxyRanges(trustedProxies)
	if !containsTrustedProxy(remote, trustedRanges) || strings.TrimSpace(forwardedFor) == "" {
		return remote.String()
	}

	current := remote
	hops := strings.Split(forwardedFor, ",")
	for i := len(hops) - 1; i >= 0; i-- {
		if !containsTrustedProxy(current, trustedRanges) {
			return current.String()
		}
		hop := net.ParseIP(strings.TrimSpace(hops[i]))
		if hop == nil {
			return remote.String()
		}
		current = hop
	}
	return current.String()
}

func parseTrustedProxyRanges(values []string) []*net.IPNet {
	ranges := make([]*net.IPNet, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if ip := net.ParseIP(value); ip != nil {
			bits := 128
			if ip4 := ip.To4(); ip4 != nil {
				ip = ip4
				bits = 32
			}
			ranges = append(ranges, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		if _, network, err := net.ParseCIDR(value); err == nil {
			ranges = append(ranges, network)
		}
	}
	return ranges
}

func containsTrustedProxy(ip net.IP, trustedRanges []*net.IPNet) bool {
	for _, network := range trustedRanges {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}
