package domain

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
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
