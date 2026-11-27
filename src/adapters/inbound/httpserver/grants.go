package httpserver

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/storage"
	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/ports/outbound"
)

var errDPoPUnauthorized = errors.New("DPoP proof-of-possession required")

// grantRegistry manages RFC-0002 PolicyGrants, nonce consumption, DPoP JTI replay
// guards, Custodian ACLs, and hash-chained bilateral OKF-Receipts via GovernanceStorePort.
type grantRegistry struct {
	store        outbound.GovernanceStorePort
	acl          outbound.CustodianACLPort
	oversightPub *ecdh.PublicKey
}

func newGrantRegistry(
	store outbound.GovernanceStorePort,
	acl outbound.CustodianACLPort,
	oversightPub *ecdh.PublicKey,
) *grantRegistry {
	if store == nil {
		s, err := storage.NewFileGovernanceStore("")
		if err != nil {
			panic(fmt.Sprintf("failed initializing in-memory governance store: %v", err))
		}
		store = s
	}
	return &grantRegistry{
		store:        store,
		acl:          acl,
		oversightPub: oversightPub,
	}
}

func randomHexID(prefix string, nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func requestEffectiveHTU(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host + r.URL.EscapedPath()
}

func (g *grantRegistry) issueGrant(ctx context.Context, req struct {
	SubjectID     string                       `json:"subject_id"`
	SubjectPubKey string                       `json:"subject_public_key"`
	LoA           domain.LoA                   `json:"loa"`
	AccessLayer   domain.AccessLayer           `json:"access_layer"`
	Adhesion      domain.PolicyAdhesionPayload `json:"adhesion"`
	SignatureHex  string                       `json:"signature"`
	MaxQueries    int                          `json:"max_queries"`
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

	now := time.Now().UTC()
	if expStr := strings.TrimSpace(req.Adhesion.ExpiresAt); expStr != "" {
		expTime, pErr := time.Parse(time.RFC3339, expStr)
		if pErr != nil {
			return nil, fmt.Errorf("adhesion.exp must be RFC3339 timestamp: %w", pErr)
		}
		if now.After(expTime.UTC()) {
			return nil, errors.New("adhesion payload expired")
		}
	}
	if err := g.store.ConsumeNonce(ctx, req.Adhesion.Nonce, req.Adhesion.ResourceURI, req.Adhesion.PolicyJCSSHA256, now); err != nil {
		return nil, err
	}

	loa := req.LoA
	if loa == "" {
		loa = domain.LoA1Attributed
	}
	reqLoA := domain.RequiredLoAForLayer(layer)
	if !domain.MeetsLoA(loa, reqLoA) {
		return nil, fmt.Errorf("%w: layer %s requires %s, got %s", domain.ErrInsufficientLoA, layer, reqLoA, loa)
	}

	if g.acl != nil {
		_, allowed, aclErr := g.acl.Authorize(ctx, req.SubjectID, req.Adhesion.ResourceURI, layer)
		if aclErr != nil {
			return nil, fmt.Errorf("%w: custodian ACL lookup failed: %v", domain.ErrCustodianACLDenied, aclErr)
		}
		if !allowed {
			return nil, fmt.Errorf("%w: subject %q is not authorized for %s", domain.ErrCustodianACLDenied, req.SubjectID, layer)
		}
	}

	if req.MaxQueries < 0 {
		return nil, errors.New("max_queries cannot be negative")
	}
	maxQ := req.MaxQueries
	if maxQ == 0 || maxQ > 1000 {
		maxQ = 100
	}
	ephHex := strings.TrimSpace(req.Adhesion.EphemeralPubHex)
	if ephHex == "" {
		ephHex = strings.TrimSpace(req.SubjectPubKey)
	}
	ephBytes, err := hex.DecodeString(ephHex)
	if err != nil || len(ephBytes) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("ephemeral_pub_hex must be a valid 64-char hex Ed25519 public key")
	}
	jkt := domain.ComputeEd25519JKT(ed25519.PublicKey(ephBytes))

	grant := &domain.PolicyGrant{
		GrantID:         randomHexID("grt_", 12),
		SubjectID:       strings.TrimSpace(req.SubjectID),
		AccessLayer:     layer,
		LoA:             loa,
		ResourceURI:     req.Adhesion.ResourceURI,
		PolicyJCSSHA256: req.Adhesion.PolicyJCSSHA256,
		DPVPurpose:      req.Adhesion.DPVPurpose,
		EphemeralPubHex: ephHex,
		CNFThumbprint:   jkt,
		MaxQueries:      maxQ,
		UsedQueries:     0,
		IssuedAt:        now,
		ExpiresAt:       now.Add(30 * time.Minute),
	}

	if err := g.store.SaveGrant(ctx, grant); err != nil {
		return nil, err
	}
	return grant, nil
}

func (g *grantRegistry) verifyDPoPAndConsumeGrant(
	ctx context.Context,
	r *http.Request,
	rawBody []byte,
	requiredLayer domain.AccessLayer,
	resourceURI string,
) (*domain.PolicyGrant, error) {
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if authHeader == "" {
		if strings.TrimSpace(r.Header.Get("X-OKF-Grant-ID")) != "" {
			return nil, fmt.Errorf("%w: bare X-OKF-Grant-ID bearer token rejected on %s; send Authorization: DPoP <grant_id>", errDPoPUnauthorized, requiredLayer)
		}
		return nil, domain.ErrPolicyConsentRequired
	}
	if len(authHeader) < 6 || !strings.EqualFold(authHeader[:5], "dpop ") {
		return nil, fmt.Errorf("%w: Authorization header must use the DPoP scheme", errDPoPUnauthorized)
	}
	grantID := strings.TrimSpace(authHeader[5:])
	if grantID == "" {
		return nil, domain.ErrPolicyConsentRequired
	}

	digestHeader := strings.TrimSpace(r.Header.Get("Content-Digest"))
	if digestHeader == "" || !domain.VerifyRFC9530ContentDigest(digestHeader, rawBody) {
		return nil, fmt.Errorf("%w: missing or mismatched RFC 9530 Content-Digest header", errDPoPUnauthorized)
	}

	dpopHeader := strings.TrimSpace(r.Header.Get("DPoP"))
	if dpopHeader == "" {
		return nil, fmt.Errorf("%w: missing DPoP proof JWT header", errDPoPUnauthorized)
	}

	grant, err := g.store.GetGrant(ctx, grantID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	jti, err := domain.VerifyDPoPProof(dpopHeader, r.Method, requestEffectiveHTU(r), grantID, grant.CNFThumbprint, now)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errDPoPUnauthorized, err)
	}
	if err := g.store.RecordDPoPJTI(ctx, jti, now.Add(2*time.Minute), now); err != nil {
		return nil, fmt.Errorf("%w: %v", errDPoPUnauthorized, err)
	}

	if err := g.authorizeACL(ctx, grant.SubjectID, effectiveResourceURI(resourceURI, grant.ResourceURI), requiredLayer); err != nil {
		return nil, err
	}

	return g.store.ConsumeGrant(ctx, grantID, requiredLayer, resourceURI, now)
}

func effectiveResourceURI(requested, bound string) string {
	if clean := strings.TrimSpace(requested); clean != "" {
		return clean
	}
	return strings.TrimSpace(bound)
}

func (g *grantRegistry) authorizeACL(ctx context.Context, subjectID, resourceURI string, layer domain.AccessLayer) error {
	if g.acl == nil {
		return nil
	}
	_, allowed, aclErr := g.acl.Authorize(ctx, subjectID, resourceURI, layer)
	if aclErr != nil {
		return fmt.Errorf("%w: custodian ACL lookup failed: %v", domain.ErrCustodianACLDenied, aclErr)
	}
	if !allowed {
		return fmt.Errorf("%w: subject %q is not authorized for %s", domain.ErrCustodianACLDenied, subjectID, layer)
	}
	return nil
}

func (g *grantRegistry) consumeGrantWithACL(ctx context.Context, grantID string, requiredLayer domain.AccessLayer, resourceURI string) (*domain.PolicyGrant, error) {
	grant, err := g.store.GetGrant(ctx, grantID)
	if err != nil {
		return nil, err
	}
	if err := g.authorizeACL(ctx, grant.SubjectID, effectiveResourceURI(resourceURI, grant.ResourceURI), requiredLayer); err != nil {
		return nil, err
	}
	return g.store.ConsumeGrant(ctx, grantID, requiredLayer, resourceURI, time.Now().UTC())
}

func (g *grantRegistry) signReceiptHeader(ctx context.Context, grant *domain.PolicyGrant, reqBody, respBody []byte) (string, error) {
	epochKey, err := g.store.GetOrCreateEpochKey(ctx)
	if err != nil {
		return "", err
	}
	actorPseudonym := domain.ComputeActorPseudonym(epochKey, grant.SubjectID)

	var escrow *domain.AuditEscrowEnvelope
	if g.oversightPub != nil {
		evidence, mErr := json.Marshal(map[string]string{
			"subject_id":  grant.SubjectID,
			"grant_id":    grant.GrantID,
			"dpv_purpose": grant.DPVPurpose,
			"loa":         string(grant.LoA),
		})
		if mErr != nil {
			return "", fmt.Errorf("failed marshaling audit escrow evidence: %w", mErr)
		}
		env, sErr := domain.SealAuditEscrow(evidence, g.oversightPub)
		if sErr != nil {
			return "", fmt.Errorf("failed sealing audit escrow: %w", sErr)
		}
		escrow = env
	}

	signed, err := g.store.AppendReceiptAndEscrow(ctx, domain.OKFReceipt{
		GrantID:         grant.GrantID,
		PolicyJCSSHA256: grant.PolicyJCSSHA256,
		RequestDigest:   domain.ComputeRFC9530ContentDigest(reqBody),
		ResponseDigest:  domain.ComputeRFC9530ContentDigest(respBody),
	}, actorPseudonym, escrow)
	if err != nil {
		return "", err
	}

	raw, err := json.Marshal(signed)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func (g *grantRegistry) writePolicyConsentChallenge(
	ctx context.Context,
	w http.ResponseWriter,
	resourceURI string,
	layer domain.AccessLayer,
	policyHash string,
) {
	if policyHash == "" {
		policyHash, _ = domain.ComputePolicyJCSHash(map[string]interface{}{"access_layer": string(layer)})
	}
	gov := domain.DefaultAuthGovernanceForLayer(layer)
	expAt := time.Now().UTC().Add(10 * time.Minute)
	nonce := randomHexID("nonce_", 16)
	_ = g.store.SaveNonce(ctx, nonce, resourceURI, policyHash, expAt)

	challenge := domain.PolicyConsentChallenge{
		ErrorCode:          "POLICY_CONSENT_REQUIRED",
		ResourceURI:        resourceURI,
		AccessLayer:        layer,
		RequiredLoA:        domain.RequiredLoAForLayer(layer),
		AllowedAuthMethods: gov.AllowedMethods,
		AllowedProviders:   gov.AllowedProviders,
		PolicyJCSSHA256:    policyHash,
		PolicySummary:      fmt.Sprintf("Access to %s resource requires signed PolicyGrant (%s).", layer, domain.RequiredLoAForLayer(layer)),
		Nonce:              nonce,
		ExpiresAt:          expAt.Format(time.RFC3339),
		GrantsEndpoint:     "/okf/v1/grants",
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusPreconditionRequired) // 428
	_ = json.NewEncoder(w).Encode(challenge)
}
