package usecases

import (
	"context"
	"errors"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/ports/outbound"
)

// SearchKnowledgeUseCase orchestrates full-text and faceted search over both Knowledge
// Graph nodes and textual corpora (laws, news, decrees) behind outbound.SearchPort.
type SearchKnowledgeUseCase struct {
	port outbound.SearchPort
}

// NewSearchKnowledgeUseCase constructs a SearchKnowledgeUseCase bound to a SearchPort adapter.
func NewSearchKnowledgeUseCase(port outbound.SearchPort) *SearchKnowledgeUseCase {
	return &SearchKnowledgeUseCase{port: port}
}

func (uc *SearchKnowledgeUseCase) requirePort() error {
	if uc == nil || uc.port == nil {
		return errors.New("search backend port is not configured")
	}
	return nil
}

// EngineName returns the configured SearchPort engine name.
func (uc *SearchKnowledgeUseCase) EngineName() string {
	if uc == nil || uc.port == nil {
		return ""
	}
	return uc.port.Name()
}

// IndexDocuments indexes explicit SearchDocuments after RFC-0002 L3 fail-closed checks.
func (uc *SearchKnowledgeUseCase) IndexDocuments(ctx context.Context, docs []domain.SearchDocument) (int, error) {
	if err := uc.requirePort(); err != nil {
		return 0, err
	}
	return uc.port.Index(ctx, docs)
}

// IndexBundle walks a local OKF bundle directory and indexes all non-L3 Markdown nodes.
func (uc *SearchKnowledgeUseCase) IndexBundle(ctx context.Context, bundleDir string) (int, error) {
	if err := uc.requirePort(); err != nil {
		return 0, err
	}
	docs, err := domain.BuildSearchDocumentsFromBundle(bundleDir)
	if err != nil {
		return 0, err
	}
	if len(docs) == 0 {
		return 0, nil
	}
	return uc.port.Index(ctx, docs)
}

// IndexCatalog indexes all discovered catalog entries into the active SearchPort.
func (uc *SearchKnowledgeUseCase) IndexCatalog(ctx context.Context, cat *domain.Catalog) (int, error) {
	if err := uc.requirePort(); err != nil {
		return 0, err
	}
	docs := domain.BuildSearchDocumentsFromCatalog(cat)
	if len(docs) == 0 {
		return 0, nil
	}
	return uc.port.Index(ctx, docs)
}

// Search executes a query against the configured SearchPort.
func (uc *SearchKnowledgeUseCase) Search(ctx context.Context, q domain.SearchQuery) (*domain.SearchResult, error) {
	if err := uc.requirePort(); err != nil {
		return nil, err
	}
	return uc.port.Search(ctx, q)
}

// Delete removes documents by ID.
func (uc *SearchKnowledgeUseCase) Delete(ctx context.Context, ids []string) error {
	if err := uc.requirePort(); err != nil {
		return err
	}
	return uc.port.Delete(ctx, ids)
}

// Health verifies search backend health.
func (uc *SearchKnowledgeUseCase) Health(ctx context.Context) error {
	if err := uc.requirePort(); err != nil {
		return err
	}
	return uc.port.Health(ctx)
}
