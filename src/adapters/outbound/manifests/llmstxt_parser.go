package manifests

import (
	"context"
	"strings"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

// LLMSTxtParser parses llms.txt, llm.txt, and llms-full.txt federated catalogs using domain.ParseLLMSTxtCatalog.
type LLMSTxtParser struct{}

func NewLLMSTxtParser() *LLMSTxtParser {
	return &LLMSTxtParser{}
}

func (p *LLMSTxtParser) Name() string {
	return "llms-txt"
}

func (p *LLMSTxtParser) CanParse(filenameOrURL string, data []byte) bool {
	lower := strings.ToLower(filenameOrURL)
	if strings.HasSuffix(lower, "llms.txt") || strings.HasSuffix(lower, "llm.txt") || strings.HasSuffix(lower, "llms-full.txt") {
		return true
	}
	content := string(data)
	return strings.Contains(content, "# ") && strings.Contains(content, "- [")
}

func (p *LLMSTxtParser) ParseManifest(ctx context.Context, data []byte, baseURL string) (*domain.PackageManifest, error) {
	cat, err := p.ParseCatalog(data, baseURL)
	if err != nil {
		return nil, err
	}

	return &domain.PackageManifest{
		Title:       cat.Title,
		Description: cat.Description,
		Format:      domain.PackageFormatLLMSTxt,
		Resources:   make([]domain.Resource, 0),
		Metadata: map[string]interface{}{
			"source_url": cat.SourceURL,
			"entries":    cat.Entries,
		},
	}, nil
}

func (p *LLMSTxtParser) ParseCatalog(data []byte, sourceURL string) (*domain.Catalog, error) {
	return domain.ParseLLMSTxtCatalog(data, sourceURL)
}
