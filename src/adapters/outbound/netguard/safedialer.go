package netguard

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

// EgressPolicy controls outbound SSRF checks for HTTP clients and adapters.
// Metadata endpoints (169.254.0.0/16, fe80::/10, 0.0.0.0/8, ::/128) are
// ALWAYS blocked regardless of policy flags.
type EgressPolicy struct {
	AllowPrivateHosts bool
	MaxRedirects      int
}

var alwaysBlockedCIDRs = mustParseCIDRs([]string{
	"169.254.0.0/16", // Cloud metadata / IPv4 link-local
	"fe80::/10",      // IPv6 link-local (including AWS/GCP/Azure IPv6 metadata)
	"0.0.0.0/8",      // "This" network / unspecified alias
	"::/128",         // IPv6 unspecified
})

var privateOrReservedCIDRs = mustParseCIDRs([]string{
	"127.0.0.0/8",    // IPv4 loopback
	"10.0.0.0/8",     // RFC1918
	"172.16.0.0/12",  // RFC1918
	"192.168.0.0/16", // RFC1918
	"100.64.0.0/10",  // CGNAT (RFC 6598)
	"::1/128",        // IPv6 loopback
	"fc00::/7",       // IPv6 ULA
})

func mustParseCIDRs(cidrs []string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, raw := range cidrs {
		_, ipNet, err := net.ParseCIDR(raw)
		if err == nil && ipNet != nil {
			out = append(out, ipNet)
		}
	}
	return out
}

func ipInAnyCIDR(ip net.IP, nets []*net.IPNet) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// IsBlockedIP reports whether ip is blocked under the given EgressPolicy.
func IsBlockedIP(ip net.IP, policy EgressPolicy) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}
	if ipInAnyCIDR(ip, alwaysBlockedCIDRs) {
		return true
	}
	if policy.AllowPrivateHosts {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ipInAnyCIDR(ip, privateOrReservedCIDRs)
}

// HostIsBlocked reports whether a hostname is blocked by default SSRF egress policy.
func HostIsBlocked(host string) bool {
	return HostIsBlockedWithPolicy(host, EgressPolicy{})
}

// HostIsBlockedWithPolicy reports whether a hostname resolves to a blocked IP under policy.
func HostIsBlockedWithPolicy(host string, policy EgressPolicy) bool {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return true
	}
	if !policy.AllowPrivateHosts && (strings.EqualFold(trimmed, "localhost") || strings.HasSuffix(strings.ToLower(trimmed), ".localhost")) {
		return true
	}
	if ip := net.ParseIP(trimmed); ip != nil {
		return IsBlockedIP(ip, policy)
	}
	ips, err := net.LookupIP(trimmed)
	if err != nil || len(ips) == 0 {
		return true
	}
	for _, ip := range ips {
		if IsBlockedIP(ip, policy) {
			return true
		}
	}
	return false
}

// ValidateOutboundURL restricts outbound targets to http/https URLs (OE6)
// pointing at non-private hosts.
func ValidateOutboundURL(raw string) (string, error) {
	return ValidateURL(raw, EgressPolicy{})
}

// ValidateURL validates scheme (http/https only) and egress IP policy before any dial or redirect.
func ValidateURL(raw string, policy EgressPolicy) (string, error) {
	if _, err := domain.ValidateRemoteURLScheme(raw, false); err != nil {
		return "", err
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid target URL: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("only http/https URLs are allowed")
	}
	if parsed.Hostname() == "" {
		return "", fmt.Errorf("target URL must include a host")
	}
	if HostIsBlockedWithPolicy(parsed.Hostname(), policy) {
		return "", fmt.Errorf("host '%s' is blocked by outbound SSRF policy", parsed.Hostname())
	}
	return raw, nil
}

// NewSafeHTTPClient returns an HTTP client hardened against DNS rebinding,
// cloud-metadata access, and SSRF redirect bypasses (OE6).
func NewSafeHTTPClient(timeout time.Duration, policies ...EgressPolicy) *http.Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	var policy EgressPolicy
	if len(policies) > 0 {
		policy = policies[0]
	}
	maxRedirects := policy.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = 5
	}

	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("OE6-SAFE-DIAL: invalid address %q: %w", addr, err)
			}
			cleanHost := strings.TrimSpace(host)
			if cleanHost == "" || (!policy.AllowPrivateHosts && (strings.EqualFold(cleanHost, "localhost") || strings.HasSuffix(strings.ToLower(cleanHost), ".localhost"))) {
				return nil, fmt.Errorf("OE6-SAFE-DIAL: host %q is blocked by outbound SSRF policy", host)
			}
			if ip := net.ParseIP(cleanHost); ip != nil {
				if IsBlockedIP(ip, policy) {
					return nil, fmt.Errorf("OE6-SAFE-DIAL: IP %s is blocked by outbound SSRF policy", ip.String())
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
			ipAddrs, err := net.DefaultResolver.LookupIPAddr(ctx, cleanHost)
			if err != nil || len(ipAddrs) == 0 {
				return nil, fmt.Errorf("OE6-SAFE-DIAL: DNS resolution failed for %q", host)
			}
			for _, ipa := range ipAddrs {
				if IsBlockedIP(ipa.IP, policy) {
					return nil, fmt.Errorf("OE6-SAFE-DIAL: resolved IP %s for host %q is blocked by outbound SSRF policy", ipa.IP.String(), host)
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ipAddrs[0].IP.String(), port))
		},
		TLSHandshakeTimeout: 10 * time.Second,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("OE6-SAFE-DIAL: stopped after %d redirects", maxRedirects)
			}
			if _, err := ValidateURL(req.URL.String(), policy); err != nil {
				return fmt.Errorf("OE6-SAFE-DIAL: redirect target rejected: %w", err)
			}
			return nil
		},
	}
}
