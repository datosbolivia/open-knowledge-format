package domain

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

// AccessLayer represents the progressive OKF/ODKF RFC-0002 access tier (L0-L3).
type AccessLayer string

const (
	LayerL0OpenStatic    AccessLayer = "L0"
	LayerL1Attested      AccessLayer = "L1"
	LayerL2GovernedSQL   AccessLayer = "L2"
	LayerL3CleanRoomG2G  AccessLayer = "L3"
)

// LoA represents the Identity Level of Assurance (LoA-0 through LoA-3).
type LoA string

const (
	LoA0Anonymous    LoA = "LoA-0"
	LoA1Attributed   LoA = "LoA-1"
	LoA2Institutional LoA = "LoA-2"
	LoA3QualifiedQES LoA = "LoA-3"
)

// QueryModality distinguishes how a consumer accesses a dataset.
type QueryModality string

const (
	ModalityStaticRead          QueryModality = "static-read"
	ModalityAttestedComputation QueryModality = "attested-computation"
	ModalityContractCLI         QueryModality = "okf-cli"
	ModalityGovernedSQL         QueryModality = "governed-sql"
	ModalityComputeToDataJob    QueryModality = "compute-to-data"
)

// AuthMethod enumerates pluggable authentication & signing mechanisms governed by each custodian.
type AuthMethod string

const (
	AuthMethodNone             AuthMethod = "none"
	AuthMethodAPIKey           AuthMethod = "api_key"
	AuthMethodOAuth2           AuthMethod = "oauth2"
	AuthMethodOIDC             AuthMethod = "oidc"
	AuthMethodEd25519          AuthMethod = "ed25519"
	AuthMethodSSHKey           AuthMethod = "ssh_key"
	AuthMethodMTLS             AuthMethod = "mtls"
	AuthMethodX509Signature    AuthMethod = "digital_signature_x509"
	AuthMethodDocumentApproval AuthMethod = "document_approval"
)

// AuthGovernancePolicy lets each custodian/system declare which auth mechanisms, providers,
// operator-pinned public keys (e.g. machine ssh-ed25519 keys), and signature requirements are permitted.
type AuthGovernancePolicy struct {
	AllowedMethods        []AuthMethod `yaml:"allowed_methods" json:"allowed_methods"`
	AllowedProviders      []string     `yaml:"allowed_providers,omitempty" json:"allowed_providers,omitempty"`
	AllowedPublicKeys     []string     `yaml:"allowed_public_keys,omitempty" json:"allowed_public_keys,omitempty"`
	RequireSignature      bool         `yaml:"require_signature" json:"require_signature"`
	RequirePolicyAdhesion bool         `yaml:"require_policy_adhesion" json:"require_policy_adhesion"`
	MinLoA                LoA          `yaml:"min_loa,omitempty" json:"min_loa,omitempty"`
}

var (
	// ErrPolicyConsentRequired maps to HTTP 428 Precondition Required (RFC-0002 §4.1).
	ErrPolicyConsentRequired = errors.New("POLICY_CONSENT_REQUIRED")
	// ErrL1RawSQLProhibited maps to HTTP 403 Forbidden (RFC-0002 §2.1 OE8-L1-NO-RAW-SQL).
	ErrL1RawSQLProhibited = errors.New("L1_RAW_SQL_PROHIBITED")
	// ErrInsufficientLoA maps to HTTP 403 Forbidden when subject LoA < required LoA.
	ErrInsufficientLoA = errors.New("INSUFFICIENT_LOA")
	// ErrCustodianACLDenied maps to HTTP 403 Forbidden when authentication succeeds but Custodian ACL denies access.
	ErrCustodianACLDenied = errors.New("CUSTODIAN_ACL_DENIED")
	// ErrRevocationDataStale maps to HTTP 503 Service Unavailable (RFC-0002 §5.2 fail-closed CRL/OCSP).
	ErrRevocationDataStale = errors.New("ERR_REVOCATION_DATA_STALE")
	// ErrContextIsolationRequired maps to HTTP 403 Forbidden when L3 data is requested without okf.context_isolation.
	ErrContextIsolationRequired = errors.New("CONTEXT_ISOLATION_REQUIRED")
	// ErrAuthMethodNotAllowed maps to HTTP 403 Forbidden when an auth method is disallowed by custodian governance.
	ErrAuthMethodNotAllowed = errors.New("AUTH_METHOD_NOT_ALLOWED")
	// ErrAuthProviderNotAllowed maps to HTTP 403 Forbidden when an IdP/PKI provider is disallowed by custodian governance.
	ErrAuthProviderNotAllowed = errors.New("AUTH_PROVIDER_NOT_ALLOWED")
	// ErrSignatureRequired maps to HTTP 403 Forbidden when custodian governance requires cryptographic signature.
	ErrSignatureRequired = errors.New("SIGNATURE_REQUIRED")
	// ErrPublicKeyNotAllowed maps to HTTP 403 Forbidden when a presented SSH/Ed25519 key is not in custodian allowed_public_keys.
	ErrPublicKeyNotAllowed = errors.New("PUBLIC_KEY_NOT_ALLOWED")
)

// DefaultAuthGovernanceForLayer returns baseline custodian auth rules for a layer when no custom override is configured.
func DefaultAuthGovernanceForLayer(layer AccessLayer) AuthGovernancePolicy {
	switch layer {
	case LayerL0OpenStatic:
		return AuthGovernancePolicy{
			AllowedMethods: []AuthMethod{AuthMethodNone},
			MinLoA:         LoA0Anonymous,
		}
	case LayerL1Attested:
		return AuthGovernancePolicy{
			AllowedMethods:        []AuthMethod{AuthMethodOIDC, AuthMethodOAuth2, AuthMethodAPIKey, AuthMethodEd25519, AuthMethodSSHKey},
			RequirePolicyAdhesion: true,
			MinLoA:                LoA1Attributed,
		}
	case LayerL2GovernedSQL:
		return AuthGovernancePolicy{
			AllowedMethods:        []AuthMethod{AuthMethodOIDC, AuthMethodOAuth2, AuthMethodEd25519, AuthMethodSSHKey, AuthMethodMTLS, AuthMethodX509Signature, AuthMethodDocumentApproval},
			RequirePolicyAdhesion: true,
			MinLoA:                LoA2Institutional,
		}
	default: // L3
		return AuthGovernancePolicy{
			AllowedMethods:        []AuthMethod{AuthMethodX509Signature, AuthMethodMTLS, AuthMethodSSHKey},
			RequireSignature:      true,
			RequirePolicyAdhesion: true,
			MinLoA:                LoA3QualifiedQES,
		}
	}
}

func normalizeAuthorizedKeyHex(rawKey string) string {
	trimmed := strings.TrimSpace(rawKey)
	if trimmed == "" {
		return ""
	}
	if pub, _, err := ResolveSignaturePublicKey(Signature{PublicKey: trimmed}); err == nil && len(pub) == ed25519.PublicKeySize {
		return hex.EncodeToString(pub)
	}
	return strings.ToLower(trimmed)
}

// ValidateAuthGovernance enforces a custodian's internal auth governance policy (which methods,
// IdP/PKI providers, operator-configured SSH/Ed25519 keys, signature requirements, and minimum LoA are permitted).
func ValidateAuthGovernance(gov AuthGovernancePolicy, method AuthMethod, provider string, isSigned bool, subjectLoA LoA, presentedPublicKey ...string) error {
	normMethod := AuthMethod(strings.ToLower(strings.TrimSpace(string(method))))
	methodAllowed := false
	for _, m := range gov.AllowedMethods {
		if AuthMethod(strings.ToLower(strings.TrimSpace(string(m)))) == normMethod {
			methodAllowed = true
			break
		}
	}
	if !methodAllowed {
		return fmt.Errorf("%w: auth method '%s' is not permitted by custodian governance", ErrAuthMethodNotAllowed, method)
	}
	if len(gov.AllowedProviders) > 0 && normMethod != AuthMethodSSHKey && normMethod != AuthMethodEd25519 {
		normProv := strings.ToLower(strings.TrimSpace(provider))
		provAllowed := false
		for _, p := range gov.AllowedProviders {
			if strings.ToLower(strings.TrimSpace(p)) == normProv && normProv != "" {
				provAllowed = true
				break
			}
		}
		if !provAllowed {
			return fmt.Errorf("%w: auth provider '%s' is not in custodian allowlist", ErrAuthProviderNotAllowed, provider)
		}
	}
	if len(gov.AllowedPublicKeys) > 0 && (normMethod == AuthMethodSSHKey || normMethod == AuthMethodEd25519) {
		pres := ""
		if len(presentedPublicKey) > 0 {
			pres = normalizeAuthorizedKeyHex(presentedPublicKey[0])
		}
		keyMatched := false
		for _, allowed := range gov.AllowedPublicKeys {
			if pres != "" && normalizeAuthorizedKeyHex(allowed) == pres {
				keyMatched = true
				break
			}
		}
		if !keyMatched {
			return fmt.Errorf("%w: presented key is not in custodian allowed_public_keys", ErrPublicKeyNotAllowed)
		}
	}
	if gov.RequireSignature && !isSigned {
		return fmt.Errorf("%w: custodian governance requires a cryptographically signed request", ErrSignatureRequired)
	}
	if gov.MinLoA != "" && !MeetsLoA(subjectLoA, gov.MinLoA) {
		return fmt.Errorf("%w: custodian governance requires %s, got %s", ErrInsufficientLoA, gov.MinLoA, subjectLoA)
	}
	return nil
}

// ParseAccessLayer normalizes and validates an access layer string.
func ParseAccessLayer(raw string) (AccessLayer, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "", "L0":
		return LayerL0OpenStatic, nil
	case "L1":
		return LayerL1Attested, nil
	case "L2":
		return LayerL2GovernedSQL, nil
	case "L3":
		return LayerL3CleanRoomG2G, nil
	default:
		return "", fmt.Errorf("%w: unknown access_layer '%s'", ErrUnenforceablePolicyConstraint, raw)
	}
}

func loaRank(l LoA) int {
	switch strings.ToUpper(strings.TrimSpace(string(l))) {
	case "LOA-0", "":
		return 0
	case "LOA-1":
		return 1
	case "LOA-2":
		return 2
	case "LOA-3":
		return 3
	default:
		return -1
	}
}

// RequiredLoAForLayer returns the minimum normative LoA for a given AccessLayer.
func RequiredLoAForLayer(layer AccessLayer) LoA {
	switch layer {
	case LayerL0OpenStatic:
		return LoA0Anonymous
	case LayerL1Attested:
		return LoA1Attributed
	case LayerL2GovernedSQL:
		return LoA2Institutional
	case LayerL3CleanRoomG2G:
		return LoA3QualifiedQES
	default:
		return LoA3QualifiedQES
	}
}

// MeetsLoA checks whether subjectLoA satisfies requiredLoA.
func MeetsLoA(subjectLoA, requiredLoA LoA) bool {
	s := loaRank(subjectLoA)
	r := loaRank(requiredLoA)
	return s >= 0 && r >= 0 && s >= r
}

// LayerAccessRequest captures the orthogonal inputs for RFC-0002 §3.2 authorization.
type LayerAccessRequest struct {
	Layer                   AccessLayer
	Modality                QueryModality
	SubjectLoA              LoA
	HasValidGrant           bool
	RevocationCheckedOK     bool
	RevocationStale         bool
	CustodianACLAllowed     bool
	AllowExternalLLMContext bool
	HostContextIsolation    bool
}

// ValidateLayerAccess enforces RFC-0002 orthogonal authorization, L1 raw SQL prohibition,
// fail-closed revocation, and L3 external LLM context isolation.
func ValidateLayerAccess(req LayerAccessRequest) error {
	if req.Layer == LayerL0OpenStatic {
		return nil
	}
	// OE8-L1-NO-RAW-SQL: free-text SQL is prohibited on L1 resources.
	if req.Layer == LayerL1Attested && req.Modality == ModalityGovernedSQL {
		return fmt.Errorf("%w: free-text SQL is prohibited on L1 resources; invoke a sanctioned attested computation or okf-cli contract", ErrL1RawSQLProhibited)
	}
	if !req.HasValidGrant {
		return fmt.Errorf("%w: signed PolicyGrant required for layer %s", ErrPolicyConsentRequired, req.Layer)
	}
	requiredLoA := RequiredLoAForLayer(req.Layer)
	if !MeetsLoA(req.SubjectLoA, requiredLoA) {
		return fmt.Errorf("%w: layer %s requires %s, got %s", ErrInsufficientLoA, req.Layer, requiredLoA, req.SubjectLoA)
	}
	if req.RevocationStale {
		return fmt.Errorf("%w: CRL/OCSP revocation data is stale (fail-closed)", ErrRevocationDataStale)
	}
	if req.Layer == LayerL3CleanRoomG2G && !req.RevocationCheckedOK {
		return fmt.Errorf("%w: L3 requires verified CRL/OCSP revocation status", ErrRevocationDataStale)
	}
	// Strict orthogonality: Authentication != Authorization
	if !req.CustodianACLAllowed {
		return fmt.Errorf("%w: authenticated subject is not authorized by Custodian ACL for layer %s", ErrCustodianACLDenied, req.Layer)
	}
	// L3 (and restricted L2) external LLM context isolation
	if (req.Layer == LayerL3CleanRoomG2G || !req.AllowExternalLLMContext) && !req.HostContextIsolation && req.Layer == LayerL3CleanRoomG2G {
		return fmt.Errorf("%w: L3 responses require host capability 'okf.context_isolation'", ErrContextIsolationRequired)
	}
	return nil
}

// PolicyConsentChallenge models the HTTP 428 Precondition Required payload (RFC-0002 §4.1).
type PolicyConsentChallenge struct {
	ErrorCode          string       `json:"error_code"`
	ResourceURI        string       `json:"resource_uri"`
	AccessLayer        AccessLayer  `json:"access_layer"`
	RequiredLoA        LoA          `json:"required_loa"`
	AllowedAuthMethods []AuthMethod `json:"allowed_auth_methods,omitempty"`
	AllowedProviders   []string     `json:"allowed_providers,omitempty"`
	PolicyJCSSHA256    string       `json:"policy_jcs_sha256"`
	PolicySummary      string       `json:"policy_summary"`
	Nonce              string       `json:"nonce"`
	ExpiresAt          string       `json:"expires_at"`
	GrantsEndpoint     string       `json:"grants_endpoint"`
}

// PolicyAdhesionPayload is the canonical JCS payload signed by the human/institutional credential in Step 1.
type PolicyAdhesionPayload struct {
	ResourceURI     string `json:"resource_uri"`
	PolicyJCSSHA256 string `json:"policy_jcs_sha256"`
	DPVPurpose      string `json:"dpv_purpose"`
	Nonce           string `json:"nonce"`
	EphemeralPubHex string `json:"ephemeral_pub_hex"`
	IssuedAt        string `json:"iat"`
	ExpiresAt       string `json:"exp"`
}

// PolicyGrant is the short-lived DPoP-bound grant issued by POST /okf/v1/grants (RFC-0002 §4.1).
type PolicyGrant struct {
	GrantID         string      `json:"grant_id"`
	SubjectID       string      `json:"subject_id"`
	AccessLayer     AccessLayer `json:"access_layer"`
	LoA             LoA         `json:"loa"`
	ResourceURI     string      `json:"resource_uri"`
	PolicyJCSSHA256 string      `json:"policy_jcs_sha256"`
	DPVPurpose      string      `json:"dpv_purpose"`
	EphemeralPubHex string      `json:"ephemeral_pub_hex"`
	CNFThumbprint   string      `json:"cnf_jkt"`
	MaxQueries      int         `json:"max_queries"`
	UsedQueries     int         `json:"used_queries"`
	IssuedAt        time.Time   `json:"issued_at"`
	ExpiresAt       time.Time   `json:"expires_at"`
	Revoked         bool        `json:"revoked"`
}

// OKFReceipt is the node-signed bilateral receipt returned with every L1-L3 response (RFC-0002 §4.2).
type OKFReceipt struct {
	ReceiptID       string `json:"receipt_id"`
	GrantID         string `json:"grant_id"`
	PolicyJCSSHA256 string `json:"policy_jcs_sha256"`
	RequestDigest   string `json:"request_digest"`
	ResponseDigest  string `json:"response_digest"`
	PrevReceiptHash string `json:"prev_receipt_hash"`
	IssuedAt        string `json:"issued_at"`
	NodePublicKey   string `json:"node_public_key"`
	SignatureHex    string `json:"signature"`
}

// ComputePolicyJCSHash computes "sha256:<hex>" over RFC 8785 JCS canonicalization of a policy object.
func ComputePolicyJCSHash(policy interface{}) (string, error) {
	canonical, err := CanonicalizeJCS(policy)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// ComputeRFC9530ContentDigest formats an RFC 9530 sha-256 Digest Field ("sha-256=:<base64>:").
func ComputeRFC9530ContentDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return "sha-256=:" + base64.StdEncoding.EncodeToString(sum[:]) + ":"
}

// VerifyRFC9530ContentDigest verifies an RFC 9530 Content-Digest header against raw body bytes.
func VerifyRFC9530ContentDigest(header string, body []byte) bool {
	expected := ComputeRFC9530ContentDigest(body)
	return hmac.Equal([]byte(strings.TrimSpace(header)), []byte(expected))
}

func receiptSigningPayload(r OKFReceipt) ([]byte, error) {
	unsigned := map[string]interface{}{
		"receipt_id":        r.ReceiptID,
		"grant_id":          r.GrantID,
		"policy_jcs_sha256": r.PolicyJCSSHA256,
		"request_digest":    r.RequestDigest,
		"response_digest":   r.ResponseDigest,
		"prev_receipt_hash": r.PrevReceiptHash,
		"issued_at":         r.IssuedAt,
		"node_public_key":   r.NodePublicKey,
	}
	canonical, err := CanonicalizeJCS(unsigned)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(canonical)
	return sum[:], nil
}

// SignOKFReceipt signs an OKFReceipt with the node's Ed25519 private key over SHA-256(JCS(unsigned)).
func SignOKFReceipt(r OKFReceipt, priv ed25519.PrivateKey) (OKFReceipt, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return OKFReceipt{}, errors.New("invalid ed25519 private key size")
	}
	pub := priv.Public().(ed25519.PublicKey)
	r.NodePublicKey = hex.EncodeToString(pub)
	if r.IssuedAt == "" {
		r.IssuedAt = time.Now().UTC().Format(time.RFC3339)
	}
	digest, err := receiptSigningPayload(r)
	if err != nil {
		return OKFReceipt{}, err
	}
	sig := ed25519.Sign(priv, digest)
	r.SignatureHex = hex.EncodeToString(sig)
	return r, nil
}

// VerifyOKFReceipt verifies the Ed25519 signature of an OKFReceipt.
func VerifyOKFReceipt(r OKFReceipt) bool {
	pubBytes, err := hex.DecodeString(strings.TrimSpace(r.NodePublicKey))
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return false
	}
	sigBytes, err := hex.DecodeString(strings.TrimSpace(r.SignatureHex))
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return false
	}
	digest, err := receiptSigningPayload(r)
	if err != nil {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(pubBytes), digest, sigBytes)
}

// ComputeActorPseudonym derives a non-PII operational log pseudonym HMAC-SHA256(K_epoch, subject_id).
func ComputeActorPseudonym(epochKey []byte, subjectID string) string {
	mac := hmac.New(sha256.New, epochKey)
	mac.Write([]byte(strings.TrimSpace(subjectID)))
	return hex.EncodeToString(mac.Sum(nil))
}

// AuditEscrowEnvelope holds an X25519 + HKDF-SHA256 + AES-256-GCM write-only encrypted audit evidence record (RFC-0002 §5.1).
type AuditEscrowEnvelope struct {
	Algorithm       string `json:"alg"` // "X25519-HKDF-SHA256-AES256GCM"
	EphemeralPubHex string `json:"epk"`
	NonceHex        string `json:"nonce"`
	CiphertextHex   string `json:"ciphertext"`
}

func deriveEscrowKey(sharedSecret, ephPub, recipientPub []byte) []byte {
	// RFC 5869 HKDF-SHA256: Extract(salt=ephPub||recipientPub, ikm=sharedSecret) -> Expand(prk, info, 32)
	extract := hmac.New(sha256.New, append(append([]byte(nil), ephPub...), recipientPub...))
	extract.Write(sharedSecret)
	prk := extract.Sum(nil)

	expand := hmac.New(sha256.New, prk)
	expand.Write([]byte("okf-audit-escrow-v1"))
	expand.Write([]byte{0x01})
	return expand.Sum(nil)
}

// ComputeEd25519JKT computes the RFC 7638 JWK SHA-256 thumbprint for an Ed25519 OKP public key.
func ComputeEd25519JKT(pub ed25519.PublicKey) string {
	xB64 := base64.RawURLEncoding.EncodeToString(pub)
	// Keys sorted lexicographically per RFC 7638 §3.2: crv, kty, x
	canonicalJWK := fmt.Sprintf(`{"crv":"Ed25519","kty":"OKP","x":"%s"}`, xB64)
	sum := sha256.Sum256([]byte(canonicalJWK))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func normalizeHTU(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + u.EscapedPath()
}

// VerifyDPoPProof validates a compact DPoP JWT (RFC 9449) bound to an Ed25519 ephemeral key,
// matching expectedJKT, HTTP method/URI, grant token ath hash, and ±60s freshness window.
func VerifyDPoPProof(dpopJWT, method, targetURI, accessToken, expectedJKT string, now time.Time) (string, error) {
	parts := strings.Split(strings.TrimSpace(dpopJWT), ".")
	if len(parts) != 3 {
		return "", errors.New("invalid DPoP JWT format")
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", fmt.Errorf("invalid DPoP header encoding: %w", err)
	}
	var hdr struct {
		Typ string `json:"typ"`
		Alg string `json:"alg"`
		JWK struct {
			Kty string `json:"kty"`
			Crv string `json:"crv"`
			X   string `json:"x"`
		} `json:"jwk"`
	}
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return "", fmt.Errorf("invalid DPoP header JSON: %w", err)
	}
	if strings.ToLower(hdr.Typ) != "dpop+jwt" || hdr.Alg != "EdDSA" {
		return "", errors.New("DPoP header requires typ='dpop+jwt' and alg='EdDSA'")
	}
	if hdr.JWK.Kty != "OKP" || hdr.JWK.Crv != "Ed25519" {
		return "", errors.New("DPoP jwk must be OKP Ed25519")
	}
	pubBytes, err := base64.RawURLEncoding.DecodeString(hdr.JWK.X)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return "", errors.New("invalid Ed25519 DPoP jwk.x")
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return "", errors.New("invalid DPoP signature")
	}
	if !ed25519.Verify(ed25519.PublicKey(pubBytes), []byte(parts[0]+"."+parts[1]), sigBytes) {
		return "", errors.New("DPoP signature verification failed")
	}
	actualJKT := ComputeEd25519JKT(ed25519.PublicKey(pubBytes))
	if expectedJKT != "" && !hmac.Equal([]byte(actualJKT), []byte(expectedJKT)) {
		return "", errors.New("DPoP JWK thumbprint mismatch (cnf.jkt)")
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("invalid DPoP payload encoding: %w", err)
	}
	var claims struct {
		JTI string `json:"jti"`
		HTM string `json:"htm"`
		HTU string `json:"htu"`
		IAT int64  `json:"iat"`
		ATH string `json:"ath"`
	}
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return "", fmt.Errorf("invalid DPoP claims JSON: %w", err)
	}
	if strings.TrimSpace(claims.JTI) == "" {
		return "", errors.New("DPoP jti is required")
	}
	if strings.ToUpper(strings.TrimSpace(claims.HTM)) != strings.ToUpper(strings.TrimSpace(method)) {
		return "", fmt.Errorf("DPoP htm mismatch: expected %s, got %s", method, claims.HTM)
	}
	if normalizeHTU(claims.HTU) == "" || normalizeHTU(claims.HTU) != normalizeHTU(targetURI) {
		return "", fmt.Errorf("DPoP htu mismatch: %s vs %s", claims.HTU, targetURI)
	}
	if claims.IAT < now.Unix()-60 || claims.IAT > now.Unix()+60 {
		return "", errors.New("DPoP iat outside +-60s window")
	}
	if accessToken != "" {
		tokenSum := sha256.Sum256([]byte(accessToken))
		expectedATH := base64.RawURLEncoding.EncodeToString(tokenSum[:])
		if !hmac.Equal([]byte(strings.TrimSpace(claims.ATH)), []byte(expectedATH)) {
			return "", errors.New("DPoP ath access token hash mismatch")
		}
	}
	return strings.TrimSpace(claims.JTI), nil
}

// SealAuditEscrow encrypts sensitive identity/certificate evidence under an oversight X25519 public key.
func SealAuditEscrow(plaintext []byte, oversightPub *ecdh.PublicKey) (*AuditEscrowEnvelope, error) {
	if oversightPub == nil || oversightPub.Curve() != ecdh.X25519() {
		return nil, errors.New("oversight public key must be X25519")
	}
	ephPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	shared, err := ephPriv.ECDH(oversightPub)
	if err != nil {
		return nil, err
	}
	aesKey := deriveEscrowKey(shared, ephPriv.PublicKey().Bytes(), oversightPub.Bytes())
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, plaintext, []byte("okf-audit-escrow-v1"))
	return &AuditEscrowEnvelope{
		Algorithm:       "X25519-HKDF-SHA256-AES256GCM",
		EphemeralPubHex: hex.EncodeToString(ephPriv.PublicKey().Bytes()),
		NonceHex:        hex.EncodeToString(nonce),
		CiphertextHex:   hex.EncodeToString(ct),
	}, nil
}

// OpenAuditEscrow decrypts an AuditEscrowEnvelope using the oversight X25519 private key.
func OpenAuditEscrow(env *AuditEscrowEnvelope, oversightPriv *ecdh.PrivateKey) ([]byte, error) {
	if env == nil || oversightPriv == nil || oversightPriv.Curve() != ecdh.X25519() {
		return nil, errors.New("invalid escrow envelope or oversight private key")
	}
	ephPubBytes, err := hex.DecodeString(env.EphemeralPubHex)
	if err != nil {
		return nil, err
	}
	ephPub, err := ecdh.X25519().NewPublicKey(ephPubBytes)
	if err != nil {
		return nil, err
	}
	shared, err := oversightPriv.ECDH(ephPub)
	if err != nil {
		return nil, err
	}
	aesKey := deriveEscrowKey(shared, ephPub.Bytes(), oversightPriv.PublicKey().Bytes())
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce, err := hex.DecodeString(env.NonceHex)
	if err != nil {
		return nil, err
	}
	ct, err := hex.DecodeString(env.CiphertextHex)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, ct, []byte("okf-audit-escrow-v1"))
}

func layerRank(l AccessLayer) int {
	switch strings.ToUpper(strings.TrimSpace(string(l))) {
	case "L0":
		return 0
	case "L1":
		return 1
	case "L2":
		return 2
	case "L3":
		return 3
	default:
		return -1
	}
}

// AccessLayerMeets checks whether a granted AccessLayer satisfies the required AccessLayer.
func AccessLayerMeets(granted, required AccessLayer) bool {
	g := layerRank(granted)
	r := layerRank(required)
	return g >= 0 && r >= 0 && g >= r
}

// ParseOversightX25519PublicKey parses an X25519 public key encoded as 64-char hex,
// PKIX PEM ("BEGIN PUBLIC KEY"), or 32-byte standard/raw-URL base64.
func ParseOversightX25519PublicKey(raw string) (*ecdh.PublicKey, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("oversight X25519 public key cannot be empty")
	}

	if strings.Contains(trimmed, "-----BEGIN ") {
		block, _ := pem.Decode([]byte(trimmed))
		if block == nil {
			return nil, errors.New("invalid PEM block for oversight X25519 public key")
		}
		anyPub, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("failed parsing PKIX oversight public key: %w", err)
		}
		pub, ok := anyPub.(*ecdh.PublicKey)
		if !ok || pub.Curve() != ecdh.X25519() {
			return nil, errors.New("oversight public key must be X25519")
		}
		return pub, nil
	}

	if b, err := hex.DecodeString(trimmed); err == nil && len(b) == 32 {
		return ecdh.X25519().NewPublicKey(b)
	}

	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(trimmed); err == nil && len(b) == 32 {
			return ecdh.X25519().NewPublicKey(b)
		}
	}

	return nil, errors.New("oversight public key must be a 64-char hex X25519 key, 32-byte base64 key, or X25519 PKIX PEM")
}

// LoadOversightX25519PublicKey loads an oversight X25519 public key from a file path
// or an inline encoded key string (hex, base64, or PEM).
func LoadOversightX25519PublicKey(spec string) (*ecdh.PublicKey, error) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return nil, errors.New("oversight public key spec cannot be empty")
	}
	if strings.HasPrefix(trimmed, "-----BEGIN ") {
		return ParseOversightX25519PublicKey(trimmed)
	}
	if len(trimmed) == 64 {
		if b, err := hex.DecodeString(trimmed); err == nil && len(b) == 32 {
			return ecdh.X25519().NewPublicKey(b)
		}
	}
	rawBytes, readErr := os.ReadFile(trimmed)
	if readErr == nil {
		return ParseOversightX25519PublicKey(string(rawBytes))
	}
	// If it does not look like a path, allow inline base64; otherwise report the file read error.
	if !strings.ContainsAny(trimmed, "/\\.") {
		if pub, err := ParseOversightX25519PublicKey(trimmed); err == nil {
			return pub, nil
		}
	}
	return nil, fmt.Errorf("failed loading oversight public key %q: %w", trimmed, readErr)
}
