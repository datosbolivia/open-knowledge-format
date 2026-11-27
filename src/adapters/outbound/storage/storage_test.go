package storage

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

func TestFileGovernanceStore_PersistenceAndGuards(t *testing.T) {
	ctx := context.Background()
	statePath := filepath.Join(t.TempDir(), "gov_state.json")

	store, err := NewFileGovernanceStore(statePath)
	if err != nil {
		t.Fatalf("NewFileGovernanceStore: %v", err)
	}
	nodeKey1, err := store.GetOrCreateNodeKey(ctx)
	if err != nil {
		t.Fatalf("GetOrCreateNodeKey: %v", err)
	}
	epoch1, err := store.GetOrCreateEpochKey(ctx)
	if err != nil {
		t.Fatalf("GetOrCreateEpochKey: %v", err)
	}

	now := time.Now().UTC()
	if err := store.SaveNonce(ctx, "nonce-1", "okf://bo/censo/personas", "sha256:abc", now.Add(5*time.Minute)); err != nil {
		t.Fatalf("SaveNonce: %v", err)
	}
	if err := store.ConsumeNonce(ctx, "nonce-1", "okf://bo/censo/personas", "sha256:abc", now); err != nil {
		t.Fatalf("ConsumeNonce: %v", err)
	}
	if err := store.ConsumeNonce(ctx, "nonce-1", "okf://bo/censo/personas", "sha256:abc", now); err == nil {
		t.Fatalf("expected error on replayed nonce")
	}

	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	grant := &domain.PolicyGrant{
		GrantID:         "grt_persist_1",
		SubjectID:       "did:web:ine.gob.bo",
		AccessLayer:     domain.LayerL2GovernedSQL,
		LoA:             domain.LoA3QualifiedQES,
		ResourceURI:     "okf://bo/censo/personas",
		PolicyJCSSHA256: "sha256:abc",
		DPVPurpose:      "dpv:OfficialStatistics",
		CNFThumbprint:   domain.ComputeEd25519JKT(pub),
		MaxQueries:      2,
		IssuedAt:        now,
		ExpiresAt:       now.Add(10 * time.Minute),
	}
	if err := store.SaveGrant(ctx, grant); err != nil {
		t.Fatalf("SaveGrant: %v", err)
	}

	// Empty resource_uri must be rejected when grant is resource-scoped.
	if _, err := store.ConsumeGrant(ctx, grant.GrantID, domain.LayerL2GovernedSQL, "", now); !errors.Is(err, domain.ErrCustodianACLDenied) {
		t.Fatalf("expected ErrCustodianACLDenied on empty resource_uri for scoped grant, got %v", err)
	}
	// Layer escalation L2 -> L3 must be rejected even if LoA == LoA-3.
	if _, err := store.ConsumeGrant(ctx, grant.GrantID, domain.LayerL3CleanRoomG2G, "okf://bo/censo/personas", now); !errors.Is(err, domain.ErrInsufficientLoA) {
		t.Fatalf("expected ErrInsufficientLoA on L2->L3 escalation, got %v", err)
	}

	if _, err := store.ConsumeGrant(ctx, grant.GrantID, domain.LayerL2GovernedSQL, "okf://bo/censo/personas", now); err != nil {
		t.Fatalf("ConsumeGrant #1: %v", err)
	}

	if err := store.RecordDPoPJTI(ctx, "jti-1", now.Add(time.Minute), now); err != nil {
		t.Fatalf("RecordDPoPJTI: %v", err)
	}

	oversightPriv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	env, err := domain.SealAuditEscrow([]byte(`{"subject_id":"did:web:ine.gob.bo"}`), oversightPriv.PublicKey())
	if err != nil {
		t.Fatalf("SealAuditEscrow: %v", err)
	}
	rcpt, err := store.AppendReceiptAndEscrow(ctx, domain.OKFReceipt{
		GrantID:         grant.GrantID,
		PolicyJCSSHA256: "sha256:abc",
		RequestDigest:   "sha-256=:req:",
		ResponseDigest:  "sha-256=:resp:",
	}, domain.ComputeActorPseudonym(epoch1, grant.SubjectID), env)
	if err != nil {
		t.Fatalf("AppendReceiptAndEscrow: %v", err)
	}
	if !domain.VerifyOKFReceipt(rcpt) {
		t.Fatalf("expected valid signed OKFReceipt")
	}

	// Reload from disk (simulating process restart) and verify state continuity.
	reloaded, err := NewFileGovernanceStore(statePath)
	if err != nil {
		t.Fatalf("reload NewFileGovernanceStore: %v", err)
	}
	nodeKey2, err := reloaded.GetOrCreateNodeKey(ctx)
	if err != nil || !nodeKey1.Equal(nodeKey2) {
		t.Fatalf("expected persisted node key across restart")
	}
	epoch2, err := reloaded.GetOrCreateEpochKey(ctx)
	if err != nil || string(epoch1) != string(epoch2) {
		t.Fatalf("expected persisted epoch key across restart")
	}
	if err := reloaded.RecordDPoPJTI(ctx, "jti-1", now.Add(time.Minute), now); err == nil {
		t.Fatalf("expected persisted JTI replay rejection after restart")
	}
	gotGrant, err := reloaded.ConsumeGrant(ctx, grant.GrantID, domain.LayerL2GovernedSQL, "okf://bo/censo/personas", now)
	if err != nil || gotGrant.UsedQueries != 2 {
		t.Fatalf("expected UsedQueries=2 after restart, got %+v (err=%v)", gotGrant, err)
	}
	// Quota exhausted after 2 queries.
	if _, err := reloaded.ConsumeGrant(ctx, grant.GrantID, domain.LayerL2GovernedSQL, "okf://bo/censo/personas", now); !errors.Is(err, domain.ErrPolicyConsentRequired) {
		t.Fatalf("expected ErrPolicyConsentRequired when max_queries exhausted, got %v", err)
	}
}

func TestNewFileGovernanceStore_CorruptFileFails(t *testing.T) {
	badPath := filepath.Join(t.TempDir(), "corrupt.json")
	if err := os.WriteFile(badPath, []byte("{not-valid-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFileGovernanceStore(badPath); err == nil {
		t.Fatalf("expected error on corrupt governance store file")
	}
}

func TestLoadCustodianACLFile_JSONAndYAML_FailClosed(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	yamlPath := filepath.Join(dir, "acl.yaml")
	yamlACL := `
allowed_subjects:
  "did:web:universidad.edu.bo": "researcher"
rules:
  - subject_id: "did:web:ine.gob.bo"
    role: "custodian"
    layers: ["L2", "L3"]
    resources: ["okf://bo/censo/*"]
`
	if err := os.WriteFile(yamlPath, []byte(yamlACL), 0o600); err != nil {
		t.Fatal(err)
	}
	acl, err := LoadCustodianACLFile(yamlPath)
	if err != nil {
		t.Fatalf("LoadCustodianACLFile yaml: %v", err)
	}
	if role, ok, _ := acl.Authorize(ctx, "did:web:ine.gob.bo", "okf://bo/censo/personas", domain.LayerL3CleanRoomG2G); !ok || role != "custodian" {
		t.Fatalf("expected ine.gob.bo allowed on L3 censo, got ok=%v role=%q", ok, role)
	}
	if _, ok, _ := acl.Authorize(ctx, "did:web:ine.gob.bo", "okf://bo/salud/dengue", domain.LayerL2GovernedSQL); ok {
		t.Fatalf("expected ine.gob.bo denied outside okf://bo/censo/*")
	}
	if _, ok, _ := acl.Authorize(ctx, "did:web:intruso.example", "okf://bo/censo/personas", domain.LayerL2GovernedSQL); ok {
		t.Fatalf("expected unknown subject denied (fail-closed)")
	}

	// Flat JSON format
	jsonPath := filepath.Join(dir, "acl.json")
	rawJSON, _ := json.Marshal(map[string]string{"did:web:umsa.bo": "analyst"})
	if err := os.WriteFile(jsonPath, rawJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	aclJSON, err := LoadCustodianACLFile(jsonPath)
	if err != nil {
		t.Fatalf("LoadCustodianACLFile json: %v", err)
	}
	if role, ok, _ := aclJSON.Authorize(ctx, "did:web:umsa.bo", "", domain.LayerL2GovernedSQL); !ok || role != "analyst" {
		t.Fatalf("expected umsa.bo allowed from flat JSON, got ok=%v role=%q", ok, role)
	}

	// Empty ACL file MUST fail closed on load
	emptyPath := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(emptyPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCustodianACLFile(emptyPath); err == nil {
		t.Fatalf("expected error loading empty ACL file")
	}
}

func BenchmarkFileGovernanceStore_PersistentCycle(b *testing.B) {
	ctx := context.Background()
	statePath := filepath.Join(b.TempDir(), "bench_gov.json")
	store, err := NewFileGovernanceStore(statePath)
	if err != nil {
		b.Fatalf("NewFileGovernanceStore: %v", err)
	}
	epochKey, _ := store.GetOrCreateEpochKey(ctx)
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	jkt := domain.ComputeEd25519JKT(pub)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now := time.Now().UTC()
		nonce := fmt.Sprintf("n_%d", i)
		grantID := fmt.Sprintf("g_%d", i)
		jti := fmt.Sprintf("jti_%d", i)
		if err := store.SaveNonce(ctx, nonce, "okf://bo/censo/personas", "sha256:p", now.Add(5*time.Minute)); err != nil {
			b.Fatal(err)
		}
		if err := store.ConsumeNonce(ctx, nonce, "okf://bo/censo/personas", "sha256:p", now); err != nil {
			b.Fatal(err)
		}
		if err := store.SaveGrant(ctx, &domain.PolicyGrant{
			GrantID:       grantID,
			SubjectID:     "did:web:ine.gob.bo",
			AccessLayer:   domain.LayerL2GovernedSQL,
			LoA:           domain.LoA2Institutional,
			ResourceURI:   "okf://bo/censo/personas",
			CNFThumbprint: jkt,
			MaxQueries:    10,
			IssuedAt:      now,
			ExpiresAt:     now.Add(10 * time.Minute),
		}); err != nil {
			b.Fatal(err)
		}
		if err := store.RecordDPoPJTI(ctx, jti, now.Add(time.Minute), now); err != nil {
			b.Fatal(err)
		}
		if _, err := store.ConsumeGrant(ctx, grantID, domain.LayerL2GovernedSQL, "okf://bo/censo/personas", now); err != nil {
			b.Fatal(err)
		}
		if _, err := store.AppendReceiptAndEscrow(ctx, domain.OKFReceipt{
			GrantID:        grantID,
			RequestDigest:  "sha-256=:req:",
			ResponseDigest: "sha-256=:resp:",
		}, domain.ComputeActorPseudonym(epochKey, "did:web:ine.gob.bo"), nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFileGovernanceStore_InMemoryCycle(b *testing.B) {
	ctx := context.Background()
	store, err := NewFileGovernanceStore("")
	if err != nil {
		b.Fatalf("NewFileGovernanceStore: %v", err)
	}
	epochKey, _ := store.GetOrCreateEpochKey(ctx)
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	jkt := domain.ComputeEd25519JKT(pub)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now := time.Now().UTC()
		nonce := fmt.Sprintf("n_%d", i)
		grantID := fmt.Sprintf("g_%d", i)
		jti := fmt.Sprintf("jti_%d", i)
		_ = store.SaveNonce(ctx, nonce, "okf://bo/censo/personas", "sha256:p", now.Add(5*time.Minute))
		_ = store.ConsumeNonce(ctx, nonce, "okf://bo/censo/personas", "sha256:p", now)
		_ = store.SaveGrant(ctx, &domain.PolicyGrant{
			GrantID:       grantID,
			SubjectID:     "did:web:ine.gob.bo",
			AccessLayer:   domain.LayerL2GovernedSQL,
			LoA:           domain.LoA2Institutional,
			ResourceURI:   "okf://bo/censo/personas",
			CNFThumbprint: jkt,
			MaxQueries:    10,
			IssuedAt:      now,
			ExpiresAt:     now.Add(10 * time.Minute),
		})
		_ = store.RecordDPoPJTI(ctx, jti, now.Add(time.Minute), now)
		_, _ = store.ConsumeGrant(ctx, grantID, domain.LayerL2GovernedSQL, "okf://bo/censo/personas", now)
		_, _ = store.AppendReceiptAndEscrow(ctx, domain.OKFReceipt{
			GrantID:        grantID,
			RequestDigest:  "sha-256=:req:",
			ResponseDigest: "sha-256=:resp:",
		}, domain.ComputeActorPseudonym(epochKey, "did:web:ine.gob.bo"), nil)
	}
}
