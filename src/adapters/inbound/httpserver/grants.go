package httpserver

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

// grantRegistry manages short-lived RFC-0002 PolicyGrants and hash-chained bilateral OKF-Receipts.
type grantRegistry struct {
	mu              sync.Mutex
	grants          map[string]*domain.PolicyGrant
	nodePriv        ed25519.PrivateKey
	prevReceiptHash string
	seq             uint64
}

func newGrantRegistry() *grantRegistry {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		// Deterministic fallback only if crypto/rand fails catastrophically
		seed := sha256.Sum256([]byte("okf-ephemeral-node-key"))
		priv = ed25519.NewKeyFromSeed(seed[:])
	}
	return &grantRegistry{
		grants:          make(map[string]*domain.PolicyGrant),
		nodePriv:        priv,
		prevReceiptHash: "genesis",
	}
}

func randomHexID(prefix string, nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func (g *grantRegistry) issueGrant(req struct {
	SubjectID       string                       `json:"subject_id"`
	SubjectPubKey   string                       `json:"subject_public_key"`
	LoA             domain.LoA                   `json:"loa"`
	AccessLayer     domain.AccessLayer           `json:"access_layer"`
	Adhesion        domain.PolicyAdhesionPayload `json:"adhesion"`
	SignatureHex    string                       `json:"signature"`
	MaxQueries      int                          `json:"max_queries"`
}) (*domain.PolicyGrant, error) {
	layer, err := domain.ParseAccessLayer(string(req.AccessLayer))
	if err != nil {
		return nil, err
	}
	if layer == domain.LayerL0OpenStatic {
		layer = domain.LayerL1Attested
	}
	if strings.TrimSpace(req.SubjectID) == "" || strings.TrimSpace(req.SubjectPubKey) == "" {
		return nil, fmt.Errorf("subject_id and subject_public_key are required")
	}
	if strings.TrimSpace(req.Adhesion.PolicyJCSSHA256) == "" || strings.TrimSpace(req.Adhesion.Nonce) == "" {
		return nil, fmt.Errorf("adhesion.policy_jcs_sha256 and adhesion.nonce are required")
	}
	if strings.TrimSpace(req.SignatureHex) == "" {
		return nil, fmt.Errorf("adhesion signature is required")
	}

	pubBytes, err := hex.DecodeString(strings.TrimSpace(req.SubjectPubKey))
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("subject_public_key must be a 64-char hex Ed25519 public key")
	}
	sigBytes, err := hex.DecodeString(strings.TrimSpace(req.SignatureHex))
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return nil, fmt.Errorf("signature must be a 128-char hex Ed25519 signature")
	}

	canonical, err := domain.CanonicalizeJCS(req.Adhesion)
	if err != nil {
		return nil, fmt.Errorf("failed to canonicalize adhesion payload: %w", err)
	}
	digest := sha256.Sum256(canonical)
	if !ed25519.Verify(ed25519.PublicKey(pubBytes), digest[:], sigBytes) {
		return nil, fmt.Errorf("invalid cryptographic signature over PolicyAdhesionPayload")
	}

	loa := req.LoA
	if loa == "" {
		loa = domain.LoA1Attributed
	}
	reqLoA := domain.RequiredLoAForLayer(layer)
	if !domain.MeetsLoA(loa, reqLoA) {
		return nil, fmt.Errorf("%w: layer %s requires %s, got %s", domain.ErrInsufficientLoA, layer, reqLoA, loa)
	}

	maxQ := req.MaxQueries
	if maxQ <= 0 || maxQ > 1000 {
		maxQ = 100
	}
	ephHex := strings.TrimSpace(req.Adhesion.EphemeralPubHex)
	if ephHex == "" {
		ephHex = strings.TrimSpace(req.SubjectPubKey)
	}
	jktSum := sha256.Sum256([]byte(ephHex))

	now := time.Now().UTC()
	grant := &domain.PolicyGrant{
		GrantID:         randomHexID("grt_", 12),
		SubjectID:       strings.TrimSpace(req.SubjectID),
		AccessLayer:     layer,
		LoA:             loa,
		ResourceURI:     req.Adhesion.ResourceURI,
		PolicyJCSSHA256: req.Adhesion.PolicyJCSSHA256,
		DPVPurpose:      req.Adhesion.DPVPurpose,
		EphemeralPubHex: ephHex,
		CNFThumbprint:   base64.RawURLEncoding.EncodeToString(jktSum[:]),
		MaxQueries:      maxQ,
		UsedQueries:     0,
		IssuedAt:        now,
		ExpiresAt:       now.Add(30 * time.Minute),
	}

	g.mu.Lock()
	g.grants[grant.GrantID] = grant
	g.mu.Unlock()
	return grant, nil
}

func (g *grantRegistry) consumeGrant(grantID string, requiredLayer domain.AccessLayer) (*domain.PolicyGrant, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	grant, ok := g.grants[strings.TrimSpace(grantID)]
	if !ok || grant == nil || grant.Revoked {
		return nil, domain.ErrPolicyConsentRequired
	}
	if time.Now().UTC().After(grant.ExpiresAt) {
		return nil, domain.ErrPolicyConsentRequired
	}
	if grant.UsedQueries >= grant.MaxQueries {
		return nil, domain.ErrPolicyConsentRequired
	}
	if !domain.MeetsLoA(grant.LoA, domain.RequiredLoAForLayer(requiredLayer)) {
		return nil, domain.ErrInsufficientLoA
	}
	grant.UsedQueries++
	return grant, nil
}

func (g *grantRegistry) signReceiptHeader(grant *domain.PolicyGrant, reqBody, respBody []byte) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.seq++
	receipt, err := domain.SignOKFReceipt(domain.OKFReceipt{
		ReceiptID:       fmt.Sprintf("rcpt_%06d", g.seq),
		GrantID:         grant.GrantID,
		PolicyJCSSHA256: grant.PolicyJCSSHA256,
		RequestDigest:   domain.ComputeRFC9530ContentDigest(reqBody),
		ResponseDigest:  domain.ComputeRFC9530ContentDigest(respBody),
		PrevReceiptHash: g.prevReceiptHash,
	}, g.nodePriv)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	g.prevReceiptHash = "sha256:" + hex.EncodeToString(sum[:])
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func writePolicyConsentChallenge(w http.ResponseWriter, resourceURI string, layer domain.AccessLayer, policyHash string) {
	if policyHash == "" {
		policyHash, _ = domain.ComputePolicyJCSHash(map[string]interface{}{"access_layer": string(layer)})
	}
	gov := domain.DefaultAuthGovernanceForLayer(layer)
	challenge := domain.PolicyConsentChallenge{
		ErrorCode:          "POLICY_CONSENT_REQUIRED",
		ResourceURI:        resourceURI,
		AccessLayer:        layer,
		RequiredLoA:        domain.RequiredLoAForLayer(layer),
		AllowedAuthMethods: gov.AllowedMethods,
		AllowedProviders:   gov.AllowedProviders,
		PolicyJCSSHA256:    policyHash,
		PolicySummary:      fmt.Sprintf("Access to %s resource requires signed PolicyGrant (%s).", layer, domain.RequiredLoAForLayer(layer)),
		Nonce:              randomHexID("nonce_", 16),
		ExpiresAt:          time.Now().UTC().Add(10 * time.Minute).Format(time.RFC3339),
		GrantsEndpoint:     "/okf/v1/grants",
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusPreconditionRequired) // 428
	_ = json.NewEncoder(w).Encode(challenge)
}
