package httpserver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
}

// HostIsBlocked reports whether a host resolves to a loopback, private,
// link-local, multicast or unspecified address (SSRF guard for the outbound
// proxy and MCP remote resource tools).
func HostIsBlocked(host string) bool {
	if strings.TrimSpace(host) == "" {
		return true
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		return true
	}
	for _, ip := range ips {
		if isBlockedIP(ip) {
			return true
		}
	}
	return false
}

// NewSafeHTTPClient returns an HTTP client hardened against DNS rebinding and
// SSRF redirect bypasses (OE6): every dialed socket verifies all resolved IPs
// post-DNS and connects directly to a verified public IP, and every redirect hop
// is re-validated by ValidateOutboundURL.
func NewSafeHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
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
			if strings.EqualFold(strings.TrimSpace(host), "localhost") || strings.TrimSpace(host) == "" {
				return nil, fmt.Errorf("OE6-SAFE-DIAL: host %q is blocked by outbound SSRF policy", host)
			}
			if ip := net.ParseIP(host); ip != nil {
				if isBlockedIP(ip) {
					return nil, fmt.Errorf("OE6-SAFE-DIAL: IP %s is blocked by outbound SSRF policy", ip.String())
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
			ipAddrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ipAddrs) == 0 {
				return nil, fmt.Errorf("OE6-SAFE-DIAL: DNS resolution failed for %q", host)
			}
			for _, ipa := range ipAddrs {
				if isBlockedIP(ipa.IP) {
					return nil, fmt.Errorf("OE6-SAFE-DIAL: resolved IP %s for host %q is blocked by outbound SSRF policy", ipa.IP.String(), host)
				}
			}
			// Connect directly to the first validated public IP (eliminates DNS rebinding TOCTOU).
			return dialer.DialContext(ctx, network, net.JoinHostPort(ipAddrs[0].IP.String(), port))
		},
		TLSHandshakeTimeout: 10 * time.Second,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("OE6-SAFE-DIAL: stopped after 5 redirects")
			}
			if _, err := ValidateOutboundURL(req.URL.String()); err != nil {
				return fmt.Errorf("OE6-SAFE-DIAL: redirect target rejected: %w", err)
			}
			return nil
		},
	}
}

// ValidateOutboundURL restricts outbound targets to http/https URLs (OE6)
// pointing at non-private hosts.
func ValidateOutboundURL(raw string) (string, error) {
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
	if HostIsBlocked(parsed.Hostname()) {
		return "", fmt.Errorf("host '%s' is not allowed by the outbound proxy policy", parsed.Hostname())
	}
	return raw, nil
}

// IsRemoteOrTriad reports whether a resource reference is a remote http(s) URL
// or a canonical triad. Local filesystem paths are rejected at the MCP/HTTP
// boundary to prevent arbitrary local file reads.
func IsRemoteOrTriad(ref string) bool {
	trimmed := strings.TrimSpace(ref)
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		return true
	}
	if IsForbiddenLocalRef(trimmed) {
		return false
	}
	_, err := domain.ParseTriad(trimmed)
	return err == nil
}

// IsForbiddenLocalRef reports whether a reference points at an arbitrary local
// file: absolute paths, file:// URIs, Windows drive-letter paths, dotted
// traversal, or shared-network UNC paths.
func IsForbiddenLocalRef(ref string) bool {
	if ref == "" {
		return true
	}
	if strings.HasPrefix(ref, "file://") || strings.HasPrefix(ref, "\\\\") {
		return true
	}
	if filepath.IsAbs(ref) {
		return true
	}
	if len(ref) >= 2 && ref[1] == ':' {
		c := ref[0]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			return true
		}
	}
	for _, seg := range strings.Split(strings.ReplaceAll(ref, "\\", "/"), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}
