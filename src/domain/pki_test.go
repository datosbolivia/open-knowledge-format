package domain

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func generateTestCAAndLeaf(t *testing.T, serial int64, oids []asn1.ObjectIdentifier) (*x509.Certificate, *ecdsa.PrivateKey, []byte, []byte) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ca keygen: %v", err)
	}
	now := time.Now().UTC()
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "ADSIB Test Root CA", Country: []string{"BO"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create ca cert: %v", err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("leaf keygen: %v", err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber:      big.NewInt(serial),
		Subject:           pkix.Name{CommonName: "Juan Perez (MEFP)", Country: []string{"BO"}},
		NotBefore:         now.Add(-time.Hour),
		NotAfter:          now.Add(12 * time.Hour),
		KeyUsage:          x509.KeyUsageDigitalSignature,
		ExtKeyUsage:       []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		PolicyIdentifiers: oids,
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create leaf cert: %v", err)
	}
	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
	return caCert, caKey, caPEM, leafPEM
}

func TestVerifyX509Credential_FirmaDigitalProfile_CRLFailClosed(t *testing.T) {
	// 1. Verify bundled schemas/pki_profiles.yaml parses cleanly
	rawProfiles, err := os.ReadFile(filepath.Join("..", "..", "schemas", "pki_profiles.yaml"))
	if err != nil {
		t.Fatalf("read pki_profiles.yaml: %v", err)
	}
	cfg, err := LoadPKIProfiles(rawProfiles)
	if err != nil {
		t.Fatalf("LoadPKIProfiles: %v", err)
	}
	boProfile, err := cfg.FindProfile("bo-adsib-ley164")
	if err != nil {
		t.Fatalf("FindProfile bo-adsib-ley164: %v", err)
	}
	if len(boProfile.CRLURLs) != 3 || len(boProfile.OCSPURLs) != 3 {
		t.Fatalf("expected 3 real CRL URLs and 3 OCSP URLs for firmadigital.bo, got %d / %d", len(boProfile.CRLURLs), len(boProfile.OCSPURLs))
	}
	cdProfile, err := cfg.FindOIDCProfile("bo-ciudadania-digital")
	if err != nil {
		t.Fatalf("FindOIDCProfile bo-ciudadania-digital: %v", err)
	}
	if cdProfile.LoA != LoA2Institutional || cdProfile.DiscoveryPath != "/.well-known/openid-configuration" {
		t.Fatalf("unexpected Ciudadania Digital OIDC profile: %+v", cdProfile)
	}

	hwOID, _ := ParseOIDString(boProfile.PolicyOIDs["hardware_token"])
	pubOffOID, _ := ParseOIDString(boProfile.PolicyOIDs["public_official"])
	caCert, caKey, caPEM, leafPEM := generateTestCAAndLeaf(t, 0xABCD, []asn1.ObjectIdentifier{hwOID, pubOffOID})
	boProfile.RootCAsPEM = []string{string(caPEM)}

	now := time.Now().UTC()
	crlCache := NewCRLCache()

	// 2. Without CRL loaded -> MUST fail closed with ErrRevocationDataStale
	if _, err := VerifyX509Credential(boProfile, leafPEM, nil, crlCache, now); !errors.Is(err, ErrRevocationDataStale) {
		t.Fatalf("expected ErrRevocationDataStale without CRL, got %v", err)
	}

	// 3. Load fresh signed CRL (empty revocations) -> MUST succeed and extract OID classes
	freshCRL, err := x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
		Number:     big.NewInt(1),
		ThisUpdate: now.Add(-time.Minute),
		NextUpdate: now.Add(time.Hour),
	}, caCert, caKey)
	if err != nil {
		t.Fatalf("CreateRevocationList: %v", err)
	}
	if err := crlCache.LoadSignedCRL(boProfile.ID, freshCRL, caCert); err != nil {
		t.Fatalf("LoadSignedCRL: %v", err)
	}

	ident, err := VerifyX509Credential(boProfile, leafPEM, nil, crlCache, now)
	if err != nil {
		t.Fatalf("expected valid LoA-3 verification, got %v", err)
	}
	if ident.LoA != LoA3QualifiedQES || ident.ProfileID != "bo-adsib-ley164" || ident.SerialHex != "ABCD" {
		t.Fatalf("unexpected verified identity: %+v", ident)
	}
	if len(ident.CertClasses) != 2 {
		t.Fatalf("expected 2 matched OID classes (hardware_token, public_official), got %v", ident.CertClasses)
	}

	// 4. Stale CRL (now after NextUpdate) -> MUST fail closed with ErrRevocationDataStale
	if _, err := VerifyX509Credential(boProfile, leafPEM, nil, crlCache, now.Add(2*time.Hour)); !errors.Is(err, ErrRevocationDataStale) {
		t.Fatalf("expected ErrRevocationDataStale for expired CRL, got %v", err)
	}

	// 5. Revoked serial in fresh CRL -> MUST fail closed with ErrCertificateRevoked
	revokedCRL, err := x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
		Number:     big.NewInt(2),
		ThisUpdate: now.Add(-time.Minute),
		NextUpdate: now.Add(time.Hour),
		RevokedCertificateEntries: []x509.RevocationListEntry{
			{SerialNumber: big.NewInt(0xABCD), RevocationTime: now.Add(-30 * time.Second)},
		},
	}, caCert, caKey)
	if err != nil {
		t.Fatalf("CreateRevocationList revoked: %v", err)
	}
	if err := crlCache.LoadSignedCRL(boProfile.ID, revokedCRL, caCert); err != nil {
		t.Fatalf("LoadSignedCRL revoked: %v", err)
	}
	if _, err := VerifyX509Credential(boProfile, leafPEM, nil, crlCache, now); !errors.Is(err, ErrCertificateRevoked) {
		t.Fatalf("expected ErrCertificateRevoked, got %v", err)
	}
}
