package domain

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAccessLayerMeets(t *testing.T) {
	if !AccessLayerMeets(LayerL3CleanRoomG2G, LayerL2GovernedSQL) {
		t.Fatalf("expected L3 to satisfy L2")
	}
	if !AccessLayerMeets(LayerL2GovernedSQL, LayerL2GovernedSQL) {
		t.Fatalf("expected L2 to satisfy L2")
	}
	if AccessLayerMeets(LayerL2GovernedSQL, LayerL3CleanRoomG2G) {
		t.Fatalf("expected L2 NOT to satisfy L3")
	}
	if AccessLayerMeets(AccessLayer("L99"), LayerL0OpenStatic) {
		t.Fatalf("expected invalid layer NOT to satisfy L0")
	}
}

func TestLoadOversightX25519PublicKey_Formats(t *testing.T) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub := priv.PublicKey()

	// 1. Inline 64-char hex
	hexStr := hex.EncodeToString(pub.Bytes())
	gotHex, err := LoadOversightX25519PublicKey(hexStr)
	if err != nil || !gotHex.Equal(pub) {
		t.Fatalf("hex load failed: %v", err)
	}

	// 2. PKIX PEM file
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	pemPath := filepath.Join(t.TempDir(), "oversight.pub.pem")
	if err := os.WriteFile(pemPath, pemBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	gotPEM, err := LoadOversightX25519PublicKey(pemPath)
	if err != nil || !gotPEM.Equal(pub) {
		t.Fatalf("PEM file load failed: %v", err)
	}

	// 3. Base64 file
	b64Path := filepath.Join(t.TempDir(), "oversight.b64")
	if err := os.WriteFile(b64Path, []byte(base64.StdEncoding.EncodeToString(pub.Bytes())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gotB64, err := LoadOversightX25519PublicKey(b64Path)
	if err != nil || !gotB64.Equal(pub) {
		t.Fatalf("base64 file load failed: %v", err)
	}

	// 4. Reject non-X25519 PKIX PEM (e.g. Ed25519)
	edPub, _, _ := ed25519.GenerateKey(rand.Reader)
	edDER, _ := x509.MarshalPKIXPublicKey(edPub)
	edPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: edDER})
	if _, err := ParseOversightX25519PublicKey(string(edPEM)); err == nil {
		t.Fatalf("expected error for non-X25519 Ed25519 PKIX PEM")
	}

	// 5. Missing file path must fail loudly
	if _, err := LoadOversightX25519PublicKey(filepath.Join(t.TempDir(), "missing.pub")); err == nil {
		t.Fatalf("expected error for missing oversight key file")
	}
}

func BenchmarkValidateConceptContent(b *testing.B) {
	sample := `---
type: dataset
title: Calidad del Aire Bolivia 2024
description: Serie horaria de material particulado PM2.5.
tags: [ambiente, bolivia]
status: stable
access_layer: L2
generated:
  by: okf-cli/0.4.1
  at: 2026-11-01T00:00:00Z
verified:
  by: process:ci-qa
  at: 2026-11-02T00:00:00Z
stale_after: 2027-01-01T00:00:00Z
sources:
  - id: red-monica
    resource: https://datos.gob.bo/red-monica.csv
    title: Red MoniCA
---
# Calidad del Aire
Concepto de prueba para benchmark reproducible de validación.
`
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rep := ValidateConceptContent(sample, "concepts/air_quality.md")
		if rep == nil || !rep.Valid {
			b.Fatalf("unexpected invalid concept: %+v", rep)
		}
	}
}

func BenchmarkVerifyDPoPProof(b *testing.B) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	grantID := "grt_bench_001"
	jkt := ComputeEd25519JKT(pub)
	athSum := sha256.Sum256([]byte(grantID))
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
	payloadJSON, _ := json.Marshal(map[string]interface{}{
		"jti": "bench-jti-1",
		"htm": "POST",
		"htu": "http://127.0.0.1:8000/api/query",
		"iat": now.Unix(),
		"ath": base64.RawURLEncoding.EncodeToString(athSum[:]),
	})
	signingInput := base64.RawURLEncoding.EncodeToString(hdrJSON) + "." + base64.RawURLEncoding.EncodeToString(payloadJSON)
	sig := ed25519.Sign(priv, []byte(signingInput))
	jwt := signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := VerifyDPoPProof(jwt, "POST", "http://127.0.0.1:8000/api/query", grantID, jkt, now); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSealAuditEscrow(b *testing.B) {
	priv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	pub := priv.PublicKey()
	payload := []byte(`{"subject_id":"did:web:ine.gob.bo","grant_id":"grt_bench","dpv_purpose":"dpv:OfficialStatistics","loa":"LoA-3"}`)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := SealAuditEscrow(payload, pub); err != nil {
			b.Fatal(err)
		}
	}
}
