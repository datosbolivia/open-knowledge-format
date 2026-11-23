package netguard

import (
	"net"
	"strings"
	"testing"
)

func TestIsBlockedIP_UnconditionalMetadataAndPrivateRanges(t *testing.T) {
	metadataIPs := []string{
		"169.254.169.254",
		"169.254.0.1",
		"fe80::1",
		"0.0.0.0",
		"::",
	}
	for _, raw := range metadataIPs {
		ip := net.ParseIP(raw)
		if !IsBlockedIP(ip, EgressPolicy{AllowPrivateHosts: true}) {
			t.Fatalf("expected metadata/unspecified IP %s to remain blocked even when AllowPrivateHosts=true", raw)
		}
	}

	privateIPs := []string{
		"127.0.0.1",
		"::1",
		"10.0.0.1",
		"172.16.5.4",
		"192.168.1.1",
		"100.64.0.1",
		"fc00::1",
	}
	for _, raw := range privateIPs {
		ip := net.ParseIP(raw)
		if !IsBlockedIP(ip, EgressPolicy{}) {
			t.Fatalf("expected private/loopback IP %s to be blocked under default EgressPolicy", raw)
		}
		if IsBlockedIP(ip, EgressPolicy{AllowPrivateHosts: true}) {
			t.Fatalf("expected private IP %s to be allowed when AllowPrivateHosts=true", raw)
		}
	}

	publicIP := net.ParseIP("1.1.1.1")
	if IsBlockedIP(publicIP, EgressPolicy{}) {
		t.Fatalf("expected public IP 1.1.1.1 to be allowed")
	}
}

func TestValidateURL_RejectsMetadataAndLoopback(t *testing.T) {
	badURLs := []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]:8080/api",
		"http://localhost:8000/api",
		"file:///etc/passwd",
		"http://0.0.0.0:8080/",
	}
	for _, raw := range badURLs {
		if _, err := ValidateOutboundURL(raw); err == nil {
			t.Fatalf("expected ValidateOutboundURL to reject %s", raw)
		}
	}
	if _, err := ValidateURL("http://169.254.169.254/latest/meta-data/", EgressPolicy{AllowPrivateHosts: true}); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("expected metadata IP to stay blocked even with AllowPrivateHosts=true, got %v", err)
	}
}
