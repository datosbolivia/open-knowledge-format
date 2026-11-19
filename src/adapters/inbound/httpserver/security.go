package httpserver

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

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
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
			return true
		}
	}
	return false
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
