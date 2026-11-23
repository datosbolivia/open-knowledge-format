package outbound

import (
	"context"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

// SearchPort is the hexagonal outbound port for indexing and searching OKF Knowledge
// Graph nodes (datasets, concepts, services, CLI tools) and textual corpora (laws,
// news, resolutions) via pluggable backends such as Typesense, SQLite FTS5, or InMem.
type SearchPort interface {
	// Name returns the engine identifier (e.g. "typesense", "sqlite-fts5", "inmem").
	Name() string
	// Index upserts validated SearchDocuments, returning the number of indexed records.
	// Implementations MUST fail closed on access_layer=L3 (domain.ErrL3IndexingProhibited).
	Index(ctx context.Context, docs []domain.SearchDocument) (int, error)
	// Search queries the index under fail-closed layer visibility constraints.
	Search(ctx context.Context, query domain.SearchQuery) (*domain.SearchResult, error)
	// Delete removes documents by canonical ID.
	Delete(ctx context.Context, ids []string) error
	// Health verifies backend readiness.
	Health(ctx context.Context) error
}
