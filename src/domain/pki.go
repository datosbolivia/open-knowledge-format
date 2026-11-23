package domain

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

var (
	// ErrCertificateRevoked indicates the leaf X.509 certificate serial appears in a verified CRL.
	ErrCertificateRevoked = errors.New("CERTIFICATE_REVOKED")
	// ErrPKIProfileNotFound indicates an unknown or unconfigured PKI trust profile.
	ErrPKIProfileNotFound = errors.New("PKI_PROFILE_NOT_FOUND")
	// ErrInvalidCertificateChain indicates RFC 5280 X.509 chain verification failed.
	ErrInvalidCertificateChain = errors.New("INVALID_CERTIFICATE_CHAIN")
)

// PKIProfileConfig models schemas/pki_profiles.yaml (RFC-0002 §3.3), covering both
// RFC 5280 X.509 PKI trust profiles and OIDC/Digital Approval identity providers.
type PKIProfileConfig struct {
	Version      string        `yaml:"version" json:"version"`
	Profiles     []PKIProfile  `yaml:"profiles" json:"profiles"`
	OIDCProfiles []OIDCProfile `yaml:"oidc_profiles" json:"oidc_profiles,omitempty"`
}

// OIDCProfile describes an externalized OpenID Connect / Digital Approval provider
// (e.g. Ciudadanía Digital Bolivia Ley 1080, ORCID OIDC, GitHub OIDC).
type OIDCProfile struct {
	ID              string   `yaml:"id" json:"id"`
	Name            string   `yaml:"name" json:"name"`
	Country         string   `yaml:"country" json:"country"`
	LoA             LoA      `yaml:"loa" json:"loa"`
	IssuerURL       string   `yaml:"issuer_url" json:"issuer_url,omitempty"`
	DeveloperPortal string   `yaml:"developer_portal" json:"developer_portal,omitempty"`
	DemoPortal      string   `yaml:"demo_portal" json:"demo_portal,omitempty"`
	DiscoveryPath   string   `yaml:"discovery_path" json:"discovery_path,omitempty"`
	Scopes          []string `yaml:"scopes" json:"scopes,omitempty"`
	Mechanisms      []string `yaml:"mechanisms" json:"mechanisms,omitempty"`
	Notes           string   `yaml:"notes" json:"notes,omitempty"`
}

// PKIProfile describes a single national or institutional RFC 5280 trust profile.
type PKIProfile struct {
	ID             string            `yaml:"id" json:"id"`
	Name           string            `yaml:"name" json:"name"`
	Country        string            `yaml:"country" json:"country"`
	LoA            LoA               `yaml:"loa" json:"loa"`
	RequireCRL     bool              `yaml:"require_crl" json:"require_crl"`
	RequireOCSP    bool              `yaml:"require_ocsp" json:"require_ocsp,omitempty"`
	RootCAsPEM     []string          `yaml:"root_cas_pem" json:"root_cas_pem,omitempty"`
	RootCASHA256   []string          `yaml:"root_cas_sha256" json:"root_cas_sha256,omitempty"`
	RootCAURLs     []string          `yaml:"root_ca_urls" json:"root_ca_urls,omitempty"`
	IssuerCertURLs []string          `yaml:"issuer_cert_urls" json:"issuer_cert_urls,omitempty"`
	CRLURLs        []string          `yaml:"crl_urls" json:"crl_urls,omitempty"`
	OCSPURLs       []string          `yaml:"ocsp_urls" json:"ocsp_urls,omitempty"`
	PolicyOIDs     map[string]string `yaml:"policy_oids" json:"policy_oids,omitempty"`
}

// VerifiedX509Identity is the canonical identity extracted after RFC 5280 chain + OID + CRL verification.
type VerifiedX509Identity struct {
	SubjectID   string   `json:"subject_id"`
	CommonName  string   `json:"common_name"`
	ProfileID   string   `json:"profile_id"`
	Country     string   `json:"country"`
	LoA         LoA      `json:"loa"`
	CertClasses []string `json:"cert_classes,omitempty"`
	SerialHex   string   `json:"serial_hex"`
	IssuerHash  string   `json:"issuer_hash"`
	NotAfter    string   `json:"not_after"`
}

// LoadPKIProfiles parses a pki_profiles.yaml document.
func LoadPKIProfiles(rawYAML []byte) (*PKIProfileConfig, error) {
	var cfg PKIProfileConfig
	if err := yaml.Unmarshal(rawYAML, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse pki_profiles.yaml: %w", err)
	}
	return &cfg, nil
}

// FindProfile returns a PKIProfile by ID.
func (c *PKIProfileConfig) FindProfile(id string) (*PKIProfile, error) {
	if c == nil {
		return nil, ErrPKIProfileNotFound
	}
	target := strings.ToLower(strings.TrimSpace(id))
	for i := range c.Profiles {
		if strings.ToLower(strings.TrimSpace(c.Profiles[i].ID)) == target {
			return &c.Profiles[i], nil
		}
	}
	return nil, fmt.Errorf("%w: '%s'", ErrPKIProfileNotFound, id)
}

// FindOIDCProfile returns an OIDCProfile by ID (e.g. "bo-ciudadania-digital").
func (c *PKIProfileConfig) FindOIDCProfile(id string) (*OIDCProfile, error) {
	if c == nil {
		return nil, ErrPKIProfileNotFound
	}
	target := strings.ToLower(strings.TrimSpace(id))
	for i := range c.OIDCProfiles {
		if strings.ToLower(strings.TrimSpace(c.OIDCProfiles[i].ID)) == target {
			return &c.OIDCProfiles[i], nil
		}
	}
	return nil, fmt.Errorf("%w: oidc '%s'", ErrPKIProfileNotFound, id)
}

type crlEntry struct {
	nextUpdate time.Time
	revoked    map[string]time.Time // uppercase hex serial -> revocation time
}

// CRLCache maintains an O(1) in-memory index of verified X.509 CRLs keyed by
// (profileID, issuerSubjectSHA256) with fail-closed freshness checks.
type CRLCache struct {
	mu      sync.RWMutex
	entries map[string]*crlEntry // "<profileID>:<issuerHash>" -> latest verified CRL
}

// NewCRLCache constructs an empty fail-closed CRLCache.
func NewCRLCache() *CRLCache {
	return &CRLCache{entries: make(map[string]*crlEntry)}
}

func subjectHashHex(rawDER []byte) string {
	sum := sha256.Sum256(rawDER)
	return hex.EncodeToString(sum[:8])
}

func crlCacheKey(profileID, issuerHash string) string {
	p := strings.ToLower(strings.TrimSpace(profileID))
	if strings.TrimSpace(issuerHash) == "" {
		return p
	}
	return p + ":" + strings.ToLower(strings.TrimSpace(issuerHash))
}

// VerifyRootCAPin checks a certificate DER against configured SHA-256 hex pins (if non-empty).
func VerifyRootCAPin(cert *x509.Certificate, pins []string) error {
	if len(pins) == 0 {
		return nil
	}
	if cert == nil {
		return errors.New("root CA certificate is nil")
	}
	sum := sha256.Sum256(cert.Raw)
	gotHex := strings.ToLower(hex.EncodeToString(sum[:]))
	for _, pin := range pins {
		cleanPin := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(pin), "sha256:"))
		if cleanPin != "" && cleanPin == gotHex {
			return nil
		}
	}
	return fmt.Errorf("%w: root CA fingerprint %s does not match configured SHA-256 pins", ErrInvalidCertificateChain, gotHex)
}

// LoadSignedCRL verifies a DER-encoded X.509 CRL against issuerCert and indexes all revoked serials
// under (profileID, issuerSubjectSHA256) so multi-generation CAs never overwrite each other.
func (c *CRLCache) LoadSignedCRL(profileID string, crlDER []byte, issuerCert *x509.Certificate) error {
	if issuerCert == nil {
		return errors.New("issuer certificate is required to verify CRL signature")
	}
	rl, err := x509.ParseRevocationList(crlDER)
	if err != nil {
		return fmt.Errorf("failed to parse X.509 CRL: %w", err)
	}
	if err := rl.CheckSignatureFrom(issuerCert); err != nil {
		return fmt.Errorf("CRL signature verification failed: %w", err)
	}
	revokedMap := make(map[string]time.Time, len(rl.RevokedCertificateEntries))
	for _, entry := range rl.RevokedCertificateEntries {
		if entry.SerialNumber != nil {
			revokedMap[strings.ToUpper(entry.SerialNumber.Text(16))] = entry.RevocationTime
		}
	}
	key := crlCacheKey(profileID, subjectHashHex(issuerCert.Raw))
	c.mu.Lock()
	c.entries[key] = &crlEntry{
		nextUpdate: rl.NextUpdate,
		revoked:    revokedMap,
	}
	c.mu.Unlock()
	return nil
}

// CheckRevocation evaluates a certificate serial against the cached CRL for (profileID, issuerHash).
// Fails closed with ErrRevocationDataStale when no CRL is loaded, NextUpdate is missing, or expired.
func (c *CRLCache) CheckRevocation(profileID string, serialHex string, now time.Time, issuerHash ...string) error {
	if c == nil {
		return fmt.Errorf("%w: CRL cache is not initialized", ErrRevocationDataStale)
	}
	iHash := ""
	if len(issuerHash) > 0 {
		iHash = issuerHash[0]
	}
	c.mu.RLock()
	entry, ok := c.entries[crlCacheKey(profileID, iHash)]
	c.mu.RUnlock()
	if !ok || entry == nil {
		return fmt.Errorf("%w: no verified CRL loaded for profile '%s' issuer '%s'", ErrRevocationDataStale, profileID, iHash)
	}
	if entry.nextUpdate.IsZero() || now.After(entry.nextUpdate) {
		return fmt.Errorf("%w: CRL for profile '%s' missing or expired nextUpdate (%s)", ErrRevocationDataStale, profileID, entry.nextUpdate.UTC().Format(time.RFC3339))
	}
	if revTime, revoked := entry.revoked[strings.ToUpper(strings.TrimSpace(serialHex))]; revoked {
		return fmt.Errorf("%w: serial %s revoked at %s", ErrCertificateRevoked, serialHex, revTime.UTC().Format(time.RFC3339))
	}
	return nil
}

func parseSingleCertPEM(pemBytes []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("invalid PEM certificate block")
	}
	return x509.ParseCertificate(block.Bytes)
}

func matchPolicyOIDClasses(cert *x509.Certificate, policyOIDs map[string]string) []string {
	if len(policyOIDs) == 0 || len(cert.PolicyIdentifiers) == 0 {
		return nil
	}
	present := make(map[string]bool, len(cert.PolicyIdentifiers))
	for _, oid := range cert.PolicyIdentifiers {
		present[oid.String()] = true
	}
	var classes []string
	for className, oidStr := range policyOIDs {
		if present[strings.TrimSpace(oidStr)] {
			classes = append(classes, className)
		}
	}
	return classes
}

// ParseOIDString converts a dotted OID string (e.g. "1.3.6.1.4.1.41677.1.1") into asn1.ObjectIdentifier.
func ParseOIDString(s string) (asn1.ObjectIdentifier, error) {
	parts := strings.Split(strings.TrimSpace(s), ".")
	oid := make(asn1.ObjectIdentifier, 0, len(parts))
	for _, p := range parts {
		var n int
		if _, err := fmt.Sscanf(p, "%d", &n); err != nil {
			return nil, fmt.Errorf("invalid OID component '%s'", p)
		}
		oid = append(oid, n)
	}
	return oid, nil
}

// VerifyX509Credential validates an X.509 leaf certificate against an RFC-0002 PKIProfile,
// checking the RFC 5280 chain, certificate policy OIDs, and fail-closed CRL status.
func VerifyX509Credential(
	profile *PKIProfile,
	leafPEM []byte,
	intermediatesPEM [][]byte,
	crlCache *CRLCache,
	now time.Time,
) (*VerifiedX509Identity, error) {
	if profile == nil {
		return nil, ErrPKIProfileNotFound
	}
	if len(profile.RootCAsPEM) == 0 {
		return nil, fmt.Errorf("%w: profile '%s' has no configured root CAs", ErrInvalidCertificateChain, profile.ID)
	}
	leaf, err := parseSingleCertPEM(leafPEM)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidCertificateChain, err)
	}

	roots := x509.NewCertPool()
	for _, rootPEM := range profile.RootCAsPEM {
		cert, pErr := parseSingleCertPEM([]byte(rootPEM))
		if pErr != nil {
			return nil, fmt.Errorf("%w: invalid root CA PEM in profile '%s'", ErrInvalidCertificateChain, profile.ID)
		}
		if err := VerifyRootCAPin(cert, profile.RootCASHA256); err != nil {
			return nil, err
		}
		roots.AddCert(cert)
	}
	inters := x509.NewCertPool()
	for _, interPEM := range intermediatesPEM {
		inters.AppendCertsFromPEM(interPEM)
	}

	opts := x509.VerifyOptions{
		Roots:         roots,
		Intermediates: inters,
		CurrentTime:   now,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	}
	chains, err := leaf.Verify(opts)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidCertificateChain, err)
	}

	issuerHash := subjectHashHex(leaf.RawIssuer)
	if len(chains) > 0 && len(chains[0]) > 1 {
		issuerHash = subjectHashHex(chains[0][1].Raw)
	}
	serialHex := strings.ToUpper(leaf.SerialNumber.Text(16))
	if profile.RequireCRL {
		if err := crlCache.CheckRevocation(profile.ID, serialHex, now, issuerHash); err != nil {
			return nil, err
		}
	}
	subjSum := sha256.Sum256(leaf.RawSubject)
	subjHash := hex.EncodeToString(subjSum[:12])
	country := strings.ToLower(strings.TrimSpace(profile.Country))
	if country == "" {
		country = "int"
	}
	loa := profile.LoA
	if loa == "" {
		loa = LoA3QualifiedQES
	}

	return &VerifiedX509Identity{
		SubjectID:   fmt.Sprintf("urn:okf:qes:%s:%s:%s", country, profile.ID, subjHash),
		CommonName:  leaf.Subject.CommonName,
		ProfileID:   profile.ID,
		Country:     profile.Country,
		LoA:         loa,
		CertClasses: matchPolicyOIDClasses(leaf, profile.PolicyOIDs),
		SerialHex:   serialHex,
		IssuerHash:  issuerHash,
		NotAfter:    leaf.NotAfter.UTC().Format(time.RFC3339),
	}, nil
}
