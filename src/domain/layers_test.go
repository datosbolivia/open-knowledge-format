package domain

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestValidateLayerAccess_OrthogonalityAndL1RawSQL(t *testing.T) {
	// L0 allows anonymous static reads
	if err := ValidateLayerAccess(LayerAccessRequest{
		Layer:    LayerL0OpenStatic,
		Modality: ModalityStaticRead,
	}); err != nil {
		t.Fatalf("expected L0 static read to pass, got %v", err)
	}

	// OE8-L1-NO-RAW-SQL: L1 must prohibit free-text SQL even with valid grant and LoA-3
	err := ValidateLayerAccess(LayerAccessRequest{
		Layer:               LayerL1Attested,
		Modality:            ModalityGovernedSQL,
		SubjectLoA:          LoA3QualifiedQES,
		HasValidGrant:       true,
		RevocationCheckedOK: true,
		CustodianACLAllowed: true,
	})
	if !errors.Is(err, ErrL1RawSQLProhibited) {
		t.Fatalf("expected ErrL1RawSQLProhibited on L1 raw SQL, got %v", err)
	}

	// Missing grant -> 428 POLICY_CONSENT_REQUIRED
	err = ValidateLayerAccess(LayerAccessRequest{
		Layer:         LayerL2GovernedSQL,
		Modality:      ModalityGovernedSQL,
		HasValidGrant: false,
	})
	if !errors.Is(err, ErrPolicyConsentRequired) {
		t.Fatalf("expected ErrPolicyConsentRequired, got %v", err)
	}

	// LoA-3 valid certificate WITHOUT Custodian ACL -> MUST be denied (AuthN != AuthZ)
	err = ValidateLayerAccess(LayerAccessRequest{
		Layer:                LayerL3CleanRoomG2G,
		Modality:             ModalityComputeToDataJob,
		SubjectLoA:           LoA3QualifiedQES,
		HasValidGrant:        true,
		RevocationCheckedOK:  true,
		CustodianACLAllowed:  false,
		HostContextIsolation: true,
	})
	if !errors.Is(err, ErrCustodianACLDenied) {
		t.Fatalf("expected ErrCustodianACLDenied when ACL=false, got %v", err)
	}

	// L3 with stale CRL -> 503 ERR_REVOCATION_DATA_STALE
	err = ValidateLayerAccess(LayerAccessRequest{
		Layer:                LayerL3CleanRoomG2G,
		Modality:             ModalityComputeToDataJob,
		SubjectLoA:           LoA3QualifiedQES,
		HasValidGrant:        true,
		RevocationStale:      true,
		CustodianACLAllowed:  true,
		HostContextIsolation: true,
	})
	if !errors.Is(err, ErrRevocationDataStale) {
		t.Fatalf("expected ErrRevocationDataStale, got %v", err)
	}

	// L3 without host okf.context_isolation -> 403 CONTEXT_ISOLATION_REQUIRED
	err = ValidateLayerAccess(LayerAccessRequest{
		Layer:                LayerL3CleanRoomG2G,
		Modality:             ModalityComputeToDataJob,
		SubjectLoA:           LoA3QualifiedQES,
		HasValidGrant:        true,
		RevocationCheckedOK:  true,
		CustodianACLAllowed:  true,
		HostContextIsolation: false,
	})
	if !errors.Is(err, ErrContextIsolationRequired) {
		t.Fatalf("expected ErrContextIsolationRequired, got %v", err)
	}

	// L3 fully compliant -> ALLOW
	if err := ValidateLayerAccess(LayerAccessRequest{
		Layer:                LayerL3CleanRoomG2G,
		Modality:             ModalityComputeToDataJob,
		SubjectLoA:           LoA3QualifiedQES,
		HasValidGrant:        true,
		RevocationCheckedOK:  true,
		CustodianACLAllowed:  true,
		HostContextIsolation: true,
	}); err != nil {
		t.Fatalf("expected compliant L3 access to pass, got %v", err)
	}
}

func TestOKFReceipt_SignVerifyAndContentDigest(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	reqDigest := ComputeRFC9530ContentDigest([]byte(`{"sql":"SELECT COUNT(*) FROM censo"}`))
	if !VerifyRFC9530ContentDigest(reqDigest, []byte(`{"sql":"SELECT COUNT(*) FROM censo"}`)) {
		t.Fatalf("expected RFC 9530 Content-Digest to verify")
	}
	if VerifyRFC9530ContentDigest(reqDigest, []byte(`{"sql":"SELECT * FROM censo"}`)) {
		t.Fatalf("expected tampered body to fail RFC 9530 Content-Digest")
	}

	policyHash, err := ComputePolicyJCSHash(map[string]interface{}{"profile": "zero_microdata", "min_group_size": 5})
	if err != nil {
		t.Fatalf("policy hash: %v", err)
	}

	signed, err := SignOKFReceipt(OKFReceipt{
		ReceiptID:       "rcpt_001",
		GrantID:         "grt_001",
		PolicyJCSSHA256: policyHash,
		RequestDigest:   reqDigest,
		ResponseDigest:  ComputeRFC9530ContentDigest([]byte(`{"rows":[[42]]}`)),
		PrevReceiptHash: "genesis",
	}, priv)
	if err != nil {
		t.Fatalf("SignOKFReceipt: %v", err)
	}
	if !VerifyOKFReceipt(signed) {
		t.Fatalf("expected valid signed OKFReceipt to verify")
	}
	tampered := signed
	tampered.ResponseDigest = "sha-256=:tampered:"
	if VerifyOKFReceipt(tampered) {
		t.Fatalf("expected tampered OKFReceipt to fail verification")
	}
}

func TestAuditEscrow_SealOpenAndPseudonym(t *testing.T) {
	oversightPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("x25519 keygen: %v", err)
	}
	secretEvidence := []byte(`{"x5c":"MII...","subject":"urn:okf:qes:bo:adsib:12345","crl_hash":"sha256:abc"}`)
	env, err := SealAuditEscrow(secretEvidence, oversightPriv.PublicKey())
	if err != nil {
		t.Fatalf("SealAuditEscrow: %v", err)
	}
	decrypted, err := OpenAuditEscrow(env, oversightPriv)
	if err != nil {
		t.Fatalf("OpenAuditEscrow: %v", err)
	}
	if string(decrypted) != string(secretEvidence) {
		t.Fatalf("escrow plaintext mismatch: got %q", string(decrypted))
	}

	// Wrong oversight key must fail to decrypt
	otherPriv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	if _, err := OpenAuditEscrow(env, otherPriv); err == nil {
		t.Fatalf("expected decryption with wrong key to fail")
	}

	p1 := ComputeActorPseudonym([]byte("epoch-2026-11"), "urn:okf:github:123456")
	p2 := ComputeActorPseudonym([]byte("epoch-2026-11"), "urn:okf:github:123456")
	p3 := ComputeActorPseudonym([]byte("epoch-2026-12"), "urn:okf:github:123456")
	if p1 != p2 || p1 == p3 || len(p1) != 64 {
		t.Fatalf("unexpected pseudonym rotation behavior: p1=%s p3=%s", p1, p3)
	}
}

func TestValidateAuthGovernance_CustodianConfigurableMethods(t *testing.T) {
	// Institution A: internal governance allows OAuth2/OIDC (Keycloak or Ciudadania Digital) without X.509 signature
	govOIDC := AuthGovernancePolicy{
		AllowedMethods:   []AuthMethod{AuthMethodOIDC, AuthMethodOAuth2},
		AllowedProviders: []string{"bo-ciudadania-digital", "keycloak"},
		RequireSignature: false,
		MinLoA:           LoA2Institutional,
	}
	if err := ValidateAuthGovernance(govOIDC, AuthMethodOIDC, "bo-ciudadania-digital", false, LoA2Institutional); err != nil {
		t.Fatalf("expected OIDC via Ciudadania Digital to pass, got %v", err)
	}
	if err := ValidateAuthGovernance(govOIDC, AuthMethodAPIKey, "keycloak", false, LoA2Institutional); !errors.Is(err, ErrAuthMethodNotAllowed) {
		t.Fatalf("expected ErrAuthMethodNotAllowed for api_key, got %v", err)
	}
	if err := ValidateAuthGovernance(govOIDC, AuthMethodOIDC, "github-oidc", false, LoA2Institutional); !errors.Is(err, ErrAuthProviderNotAllowed) {
		t.Fatalf("expected ErrAuthProviderNotAllowed for unapproved provider, got %v", err)
	}

	// Institution B: strict governance requires digital_signature_x509 via firmadigital.bo
	govStrict := AuthGovernancePolicy{
		AllowedMethods:   []AuthMethod{AuthMethodX509Signature},
		AllowedProviders: []string{"bo-adsib-ley164"},
		RequireSignature: true,
		MinLoA:           LoA3QualifiedQES,
	}
	if err := ValidateAuthGovernance(govStrict, AuthMethodX509Signature, "bo-adsib-ley164", false, LoA3QualifiedQES); !errors.Is(err, ErrSignatureRequired) {
		t.Fatalf("expected ErrSignatureRequired when unsigned, got %v", err)
	}
	if err := ValidateAuthGovernance(govStrict, AuthMethodX509Signature, "bo-adsib-ley164", true, LoA3QualifiedQES); err != nil {
		t.Fatalf("expected signed firmadigital.bo credential to pass, got %v", err)
	}

	// Institution C: self-sovereign machine SSH keys (zero external IdP/PKI required)
	pub1, _, _ := ed25519.GenerateKey(rand.Reader)
	pub2, _, _ := ed25519.GenerateKey(rand.Reader)
	pub1Hex := hex.EncodeToString(pub1)
	pub2Hex := hex.EncodeToString(pub2)
	govSSH := AuthGovernancePolicy{
		AllowedMethods:    []AuthMethod{AuthMethodSSHKey, AuthMethodEd25519},
		AllowedPublicKeys: []string{pub1Hex},
		RequireSignature:  true,
		MinLoA:            LoA1Attributed,
	}
	if err := ValidateAuthGovernance(govSSH, AuthMethodSSHKey, "", true, LoA1Attributed, pub1Hex); err != nil {
		t.Fatalf("expected operator-pinned machine SSH key to pass, got %v", err)
	}
	if err := ValidateAuthGovernance(govSSH, AuthMethodSSHKey, "", true, LoA1Attributed, pub2Hex); !errors.Is(err, ErrPublicKeyNotAllowed) {
		t.Fatalf("expected ErrPublicKeyNotAllowed for unknown machine key, got %v", err)
	}
}

func TestRFC7638Thumbprint_And_DPoPProofVerification(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	jkt := ComputeEd25519JKT(pub)
	if jkt == "" {
		t.Fatalf("expected non-empty RFC 7638 thumbprint")
	}

	grantID := "grt_test_001"
	athSum := sha256.Sum256([]byte(grantID))
	ath := base64.RawURLEncoding.EncodeToString(athSum[:])
	now := time.Now().UTC()

	hdrJSON, _ := json.Marshal(map[string]interface{}{
		"typ": "dpop+jwt",
		"alg": "EdDSA",
		"jwk": map[string]string{
			"kty": "OKP",
			"crv": "Ed25519",
			"x":   base64.RawURLEncoding.EncodeToString(pub),
		},
	})
	claimsJSON, _ := json.Marshal(map[string]interface{}{
		"jti": "jti-unique-001",
		"htm": "POST",
		"htu": "http://127.0.0.1:8080/api/query",
		"iat": now.Unix(),
		"ath": ath,
	})
	signingInput := base64.RawURLEncoding.EncodeToString(hdrJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	sig := ed25519.Sign(priv, []byte(signingInput))
	dpopJWT := fmt.Sprintf("%s.%s", signingInput, base64.RawURLEncoding.EncodeToString(sig))

	jti, err := VerifyDPoPProof(dpopJWT, "POST", "http://127.0.0.1:8080/api/query?ignored=1", grantID, jkt, now)
	if err != nil || jti != "jti-unique-001" {
		t.Fatalf("expected valid DPoP proof, got jti=%q err=%v", jti, err)
	}

	// Wrong cnf_jkt must fail closed
	if _, err := VerifyDPoPProof(dpopJWT, "POST", "http://127.0.0.1:8080/api/query", grantID, "wrong-thumbprint", now); err == nil {
		t.Fatalf("expected DPoP proof with mismatched jkt to fail")
	}
	// Wrong access token ath must fail closed
	if _, err := VerifyDPoPProof(dpopJWT, "POST", "http://127.0.0.1:8080/api/query", "other-grant", jkt, now); err == nil {
		t.Fatalf("expected DPoP proof with mismatched ath to fail")
	}
}
