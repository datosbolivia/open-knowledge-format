package outbound

import (
	"context"
	"crypto/ed25519"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

// GovernanceStorePort persists RFC-0002 node keys, challenge nonces, DPoP JTIs,
// PolicyGrants, and hash-chained AuditEscrow/OKF-Receipt logs across restarts.
type GovernanceStorePort interface {
	GetOrCreateNodeKey(ctx context.Context) (ed25519.PrivateKey, error)
	GetOrCreateEpochKey(ctx context.Context) ([]byte, error)
	SaveNonce(ctx context.Context, nonce, resourceURI, policyHash string, expiresAt time.Time) error
	ConsumeNonce(ctx context.Context, nonce, resourceURI, policyHash string, now time.Time) error
	SaveGrant(ctx context.Context, grant *domain.PolicyGrant) error
	GetGrant(ctx context.Context, grantID string) (*domain.PolicyGrant, error)
	ConsumeGrant(ctx context.Context, grantID string, requiredLayer domain.AccessLayer, resourceURI string, now time.Time) (*domain.PolicyGrant, error)
	RecordDPoPJTI(ctx context.Context, jti string, expiresAt, now time.Time) error
	AppendReceiptAndEscrow(ctx context.Context, unsignedReceipt domain.OKFReceipt, actorPseudonym string, escrow *domain.AuditEscrowEnvelope) (domain.OKFReceipt, error)
}
