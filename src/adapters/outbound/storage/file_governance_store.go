package storage

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

type persistedNonce struct {
	ResourceURI string    `json:"resource_uri"`
	PolicyHash  string    `json:"policy_hash"`
	ExpiresAt   time.Time `json:"expires_at"`
	Used        bool      `json:"used"`
}

type persistedAuditEntry struct {
	Seq            uint64                      `json:"seq"`
	ActorPseudonym string                      `json:"actor_pseudonym"`
	Receipt        domain.OKFReceipt           `json:"receipt"`
	Escrow         *domain.AuditEscrowEnvelope `json:"escrow,omitempty"`
}

type governanceStateSnapshot struct {
	NodePrivHex     string                          `json:"node_priv_hex"`
	EpochKeyHex     string                          `json:"epoch_key_hex"`
	PrevReceiptHash string                          `json:"prev_receipt_hash"`
	Seq             uint64                          `json:"seq"`
	Nonces          map[string]*persistedNonce      `json:"nonces"`
	Grants          map[string]*domain.PolicyGrant  `json:"grants"`
	UsedJTIs        map[string]time.Time            `json:"used_jtis"`
	AuditLog        []persistedAuditEntry           `json:"audit_log"`
}

// FileGovernanceStore implements outbound.GovernanceStorePort using pure Go stdlib
// (0 CGO, atomic temp-file+rename persistence under 0600 permissions, zero weak fallback keys).
type FileGovernanceStore struct {
	mu        sync.Mutex
	statePath string // optional; empty keeps ephemeral RAM state for unit tests
	state     governanceStateSnapshot
}

// NewFileGovernanceStore creates or reloads a GovernanceStorePort backed by statePath (or RAM if empty).
func NewFileGovernanceStore(statePath string) (*FileGovernanceStore, error) {
	s := &FileGovernanceStore{
		statePath: strings.TrimSpace(statePath),
		state: governanceStateSnapshot{
			PrevReceiptHash: "genesis",
			Nonces:          make(map[string]*persistedNonce),
			Grants:          make(map[string]*domain.PolicyGrant),
			UsedJTIs:        make(map[string]time.Time),
		},
	}
	if s.statePath != "" {
		if raw, err := os.ReadFile(s.statePath); err == nil && len(raw) > 0 {
			if err := json.Unmarshal(raw, &s.state); err != nil {
				return nil, fmt.Errorf("corrupt governance state file %s: %w", s.statePath, err)
			}
			if s.state.Nonces == nil {
				s.state.Nonces = make(map[string]*persistedNonce)
			}
			if s.state.Grants == nil {
				s.state.Grants = make(map[string]*domain.PolicyGrant)
			}
			if s.state.UsedJTIs == nil {
				s.state.UsedJTIs = make(map[string]time.Time)
			}
			if s.state.PrevReceiptHash == "" {
				s.state.PrevReceiptHash = "genesis"
			}
		} else if !errors.Is(err, os.ErrNotExist) && err != nil {
			return nil, err
		}
	}
	if _, err := s.GetOrCreateNodeKey(context.Background()); err != nil {
		return nil, err
	}
	if _, err := s.GetOrCreateEpochKey(context.Background()); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *FileGovernanceStore) flushLocked() error {
	if s.statePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.statePath), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	tmpPath := s.statePath + ".tmp"
	if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpPath, s.statePath)
}

func (s *FileGovernanceStore) GetOrCreateNodeKey(_ context.Context) (ed25519.PrivateKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.NodePrivHex != "" {
		b, err := hex.DecodeString(s.state.NodePrivHex)
		if err != nil || len(b) != ed25519.PrivateKeySize {
			return nil, errors.New("corrupt persisted node ed25519 key")
		}
		return ed25519.PrivateKey(b), nil
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("crypto/rand failed while generating node Ed25519 key (no fallback permitted): %w", err)
	}
	s.state.NodePrivHex = hex.EncodeToString(priv)
	if err := s.flushLocked(); err != nil {
		return nil, err
	}
	return priv, nil
}

func (s *FileGovernanceStore) GetOrCreateEpochKey(_ context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.EpochKeyHex != "" {
		return hex.DecodeString(s.state.EpochKeyHex)
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, fmt.Errorf("crypto/rand failed while generating epoch key: %w", err)
	}
	s.state.EpochKeyHex = hex.EncodeToString(k)
	if err := s.flushLocked(); err != nil {
		return nil, err
	}
	return k, nil
}

func (s *FileGovernanceStore) SaveNonce(_ context.Context, nonce, resourceURI, policyHash string, expiresAt time.Time) error {
	n := strings.TrimSpace(nonce)
	if n == "" {
		return errors.New("nonce cannot be empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Nonces[n] = &persistedNonce{
		ResourceURI: strings.TrimSpace(resourceURI),
		PolicyHash:  strings.TrimSpace(policyHash),
		ExpiresAt:   expiresAt.UTC(),
	}
	return s.flushLocked()
}

func (s *FileGovernanceStore) ConsumeNonce(_ context.Context, nonce, resourceURI, policyHash string, now time.Time) error {
	n := strings.TrimSpace(nonce)
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.state.Nonces[n]
	if !ok || rec == nil {
		return errors.New("unknown or expired server challenge nonce")
	}
	if rec.Used {
		return errors.New("challenge nonce already consumed (replay rejected)")
	}
	if now.UTC().After(rec.ExpiresAt) {
		delete(s.state.Nonces, n)
		_ = s.flushLocked()
		return errors.New("challenge nonce expired")
	}
	if rec.ResourceURI != "" && strings.TrimSpace(resourceURI) != "" && rec.ResourceURI != strings.TrimSpace(resourceURI) {
		return errors.New("challenge nonce resource_uri mismatch")
	}
	if rec.PolicyHash != "" && strings.TrimSpace(policyHash) != "" && rec.PolicyHash != strings.TrimSpace(policyHash) {
		return errors.New("challenge nonce policy_jcs_sha256 mismatch")
	}
	rec.Used = true
	return s.flushLocked()
}

func (s *FileGovernanceStore) SaveGrant(_ context.Context, grant *domain.PolicyGrant) error {
	if grant == nil || strings.TrimSpace(grant.GrantID) == "" {
		return errors.New("invalid grant")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *grant
	s.state.Grants[cp.GrantID] = &cp
	return s.flushLocked()
}

func (s *FileGovernanceStore) GetGrant(_ context.Context, grantID string) (*domain.PolicyGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	grant, ok := s.state.Grants[strings.TrimSpace(grantID)]
	if !ok || grant == nil {
		return nil, domain.ErrPolicyConsentRequired
	}
	cp := *grant
	return &cp, nil
}

func (s *FileGovernanceStore) ConsumeGrant(_ context.Context, grantID string, requiredLayer domain.AccessLayer, resourceURI string, now time.Time) (*domain.PolicyGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	grant, ok := s.state.Grants[strings.TrimSpace(grantID)]
	if !ok || grant == nil || grant.Revoked {
		return nil, domain.ErrPolicyConsentRequired
	}
	if now.UTC().After(grant.ExpiresAt) {
		return nil, domain.ErrPolicyConsentRequired
	}
	if grant.UsedQueries >= grant.MaxQueries {
		return nil, domain.ErrPolicyConsentRequired
	}
	if grant.ResourceURI != "" && grant.ResourceURI != strings.TrimSpace(resourceURI) {
		return nil, fmt.Errorf("%w: grant bound to resource '%s', cannot access '%s'", domain.ErrCustodianACLDenied, grant.ResourceURI, resourceURI)
	}
	if !domain.AccessLayerMeets(grant.AccessLayer, requiredLayer) {
		return nil, fmt.Errorf("%w: grant issued for %s cannot be used for %s", domain.ErrInsufficientLoA, grant.AccessLayer, requiredLayer)
	}
	if !domain.MeetsLoA(grant.LoA, domain.RequiredLoAForLayer(requiredLayer)) {
		return nil, domain.ErrInsufficientLoA
	}
	grant.UsedQueries++
	if err := s.flushLocked(); err != nil {
		return nil, err
	}
	cp := *grant
	return &cp, nil
}

func (s *FileGovernanceStore) RecordDPoPJTI(_ context.Context, jti string, expiresAt, now time.Time) error {
	clean := strings.TrimSpace(jti)
	if clean == "" {
		return errors.New("empty DPoP jti")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, exp := range s.state.UsedJTIs {
		if now.UTC().After(exp) {
			delete(s.state.UsedJTIs, k)
		}
	}
	if _, seen := s.state.UsedJTIs[clean]; seen {
		return errors.New("replayed DPoP jti rejected")
	}
	s.state.UsedJTIs[clean] = expiresAt.UTC()
	return s.flushLocked()
}

func (s *FileGovernanceStore) AppendReceiptAndEscrow(_ context.Context, unsignedReceipt domain.OKFReceipt, actorPseudonym string, escrow *domain.AuditEscrowEnvelope) (domain.OKFReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	privBytes, err := hex.DecodeString(s.state.NodePrivHex)
	if err != nil || len(privBytes) != ed25519.PrivateKeySize {
		return domain.OKFReceipt{}, errors.New("node key unavailable")
	}
	s.state.Seq++
	if unsignedReceipt.ReceiptID == "" {
		unsignedReceipt.ReceiptID = fmt.Sprintf("rcpt_%06d", s.state.Seq)
	}
	unsignedReceipt.PrevReceiptHash = s.state.PrevReceiptHash
	signed, err := domain.SignOKFReceipt(unsignedReceipt, ed25519.PrivateKey(privBytes))
	if err != nil {
		return domain.OKFReceipt{}, err
	}
	raw, err := json.Marshal(signed)
	if err != nil {
		return domain.OKFReceipt{}, err
	}
	sum := sha256.Sum256(raw)
	s.state.PrevReceiptHash = "sha256:" + hex.EncodeToString(sum[:])
	s.state.AuditLog = append(s.state.AuditLog, persistedAuditEntry{
		Seq:            s.state.Seq,
		ActorPseudonym: actorPseudonym,
		Receipt:        signed,
		Escrow:         escrow,
	})
	if err := s.flushLocked(); err != nil {
		return domain.OKFReceipt{}, err
	}
	return signed, nil
}
