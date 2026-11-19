package resolvers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

// LLMSTxtCatalogResolver resolves federated catalogs formatted as bilingual llms.txt (§14.6).
// Delegates parsing directly to domain.ParseLLMSTxtCatalog to preserve hexagonal outbound-adapter isolation.
type LLMSTxtCatalogResolver struct {
	httpClient *http.Client
}

// NewLLMSTxtCatalogResolver initializes the HTTP resolver with timeout.
func NewLLMSTxtCatalogResolver(timeout time.Duration) *LLMSTxtCatalogResolver {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &LLMSTxtCatalogResolver{
		httpClient: &http.Client{Timeout: timeout},
	}
}

// FetchCatalog downloads and parses llms.txt, creating a domain.Catalog instance.
func (r *LLMSTxtCatalogResolver) FetchCatalog(ctx context.Context, catalogURL string) (*domain.Catalog, error) {
	content, err := r.readContent(ctx, catalogURL)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch catalog from %s: %w", catalogURL, err)
	}

	return r.parseLLMSTxt(content, catalogURL)
}

func (r *LLMSTxtCatalogResolver) readContent(ctx context.Context, targetURL string) (string, error) {
	if strings.HasPrefix(targetURL, "file://") {
		localPath := strings.TrimPrefix(targetURL, "file://")
		data, err := os.ReadFile(localPath)
		return string(data), err
	}
	if _, err := domain.ValidateRemoteURLScheme(targetURL, false); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "okf-core/0.3")

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP error %d %s", resp.StatusCode, resp.Status)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func (r *LLMSTxtCatalogResolver) parseLLMSTxt(content, sourceURL string) (*domain.Catalog, error) {
	return domain.ParseLLMSTxtCatalog([]byte(content), sourceURL)
}
