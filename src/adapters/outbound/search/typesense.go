package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

// TypesenseConfig holds connection settings for a Typesense search cluster/sidecar.
type TypesenseConfig struct {
	BaseURL    string
	APIKey     string
	Collection string
	Timeout    time.Duration
	HTTPClient *http.Client
}

// TypesenseSearchAdapter implements outbound.SearchPort against Typesense REST API v1
// using pure Go stdlib net/http (zero CGO / zero external SDK dependencies).
type TypesenseSearchAdapter struct {
	baseURL    string
	apiKey     string
	collection string
	client     *http.Client
}

// NewTypesenseSearchAdapter validates configuration (enforcing OE6 http/https scheme)
// and constructs a TypesenseSearchAdapter.
func NewTypesenseSearchAdapter(cfg TypesenseConfig) (*TypesenseSearchAdapter, error) {
	rawURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if rawURL == "" {
		return nil, errors.New("typesense BaseURL is required")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("OE6-INVALID-SCHEME: typesense BaseURL must use http:// or https://, got '%s'", cfg.BaseURL)
	}
	col := strings.TrimSpace(cfg.Collection)
	if col == "" {
		col = "okf_knowledge"
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	return &TypesenseSearchAdapter{
		baseURL:    rawURL,
		apiKey:     strings.TrimSpace(cfg.APIKey),
		collection: col,
		client:     client,
	}, nil
}

func (t *TypesenseSearchAdapter) Name() string { return "typesense" }

func (t *TypesenseSearchAdapter) doRequest(ctx context.Context, method, path string, body []byte, contentType string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, t.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	if t.apiKey != "" {
		req.Header.Set("X-TYPESENSE-API-KEY", t.apiKey)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(resp.Body)
	return resp.StatusCode, respBytes, err
}

// EnsureCollection creates the canonical OKF Typesense schema if not yet created (idempotent on 409).
func (t *TypesenseSearchAdapter) EnsureCollection(ctx context.Context) error {
	schema := map[string]interface{}{
		"name": t.collection,
		"fields": []map[string]interface{}{
			{"name": "id", "type": "string"},
			{"name": "doc_kind", "type": "string", "facet": true},
			{"name": "title", "type": "string"},
			{"name": "content", "type": "string"},
			{"name": "uri", "type": "string", "optional": true},
			{"name": "domain", "type": "string", "facet": true, "optional": true},
			{"name": "nature", "type": "string", "facet": true, "optional": true},
			{"name": "access_layer", "type": "string", "facet": true},
			{"name": "tags", "type": "string[]", "facet": true, "optional": true},
			{"name": "skos_concepts", "type": "string[]", "facet": true, "optional": true},
			{"name": "references", "type": "string[]", "optional": true},
			{"name": "published_at", "type": "string", "optional": true},
		},
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return err
	}
	status, respBody, err := t.doRequest(ctx, http.MethodPost, "/collections", raw, "application/json")
	if err != nil {
		return err
	}
	if status == http.StatusCreated || status == http.StatusOK || status == http.StatusConflict {
		return nil
	}
	return fmt.Errorf("typesense create collection failed (HTTP %d): %s", status, string(respBody))
}

func (t *TypesenseSearchAdapter) Index(ctx context.Context, docs []domain.SearchDocument) (int, error) {
	validated := make([]domain.SearchDocument, len(docs))
	copy(validated, docs)
	for i := range validated {
		if err := domain.ValidateSearchDocument(&validated[i]); err != nil {
			return 0, err
		}
	}
	if len(validated) == 0 {
		return 0, nil
	}
	var ndjson bytes.Buffer
	for i, d := range validated {
		line, err := json.Marshal(d)
		if err != nil {
			return 0, err
		}
		if i > 0 {
			ndjson.WriteByte('\n')
		}
		ndjson.Write(line)
	}
	path := fmt.Sprintf("/collections/%s/documents/import?action=upsert", url.PathEscape(t.collection))
	status, respBody, err := t.doRequest(ctx, http.MethodPost, path, ndjson.Bytes(), "text/plain")
	if err != nil {
		return 0, err
	}
	if status < 200 || status >= 300 {
		return 0, fmt.Errorf("typesense import failed (HTTP %d): %s", status, string(respBody))
	}
	return len(validated), nil
}

func buildTypesenseFilterBy(q domain.SearchQuery) string {
	var clauses []string
	clauses = append(clauses, "access_layer:=["+strings.Join(q.AllowedLayers, ",")+"]")
	if len(q.DocKinds) > 0 {
		clauses = append(clauses, "doc_kind:=["+strings.Join(q.DocKinds, ",")+"]")
	}
	if len(q.Domains) > 0 {
		clauses = append(clauses, "domain:=["+strings.Join(q.Domains, ",")+"]")
	}
	if len(q.Natures) > 0 {
		clauses = append(clauses, "nature:=["+strings.Join(q.Natures, ",")+"]")
	}
	if len(q.Tags) > 0 {
		clauses = append(clauses, "tags:=["+strings.Join(q.Tags, ",")+"]")
	}
	return strings.Join(clauses, " && ")
}

type typesenseSearchResponse struct {
	Found        int `json:"found"`
	SearchTimeMs int `json:"search_time_ms"`
	Hits         []struct {
		Document  domain.SearchDocument `json:"document"`
		TextMatch float64               `json:"text_match"`
		Highlight map[string]struct {
			Snippet string `json:"snippet"`
		} `json:"highlight"`
	} `json:"hits"`
	FacetCounts []struct {
		FieldName string `json:"field_name"`
		Counts    []struct {
			Value string `json:"value"`
			Count int    `json:"count"`
		} `json:"counts"`
	} `json:"facet_counts"`
}

func (t *TypesenseSearchAdapter) Search(ctx context.Context, rawQuery domain.SearchQuery) (*domain.SearchResult, error) {
	q := domain.NormalizeSearchQuery(rawQuery)
	qStr := strings.TrimSpace(q.Query)
	if qStr == "" {
		qStr = "*"
	}
	numTypos := "2"
	if !*q.TypoTolerance {
		numTypos = "0"
	}
	page := (q.Offset / q.Limit) + 1

	params := url.Values{}
	params.Set("q", qStr)
	params.Set("query_by", strings.Join(q.QueryBy, ","))
	params.Set("filter_by", buildTypesenseFilterBy(q))
	params.Set("per_page", fmt.Sprintf("%d", q.Limit))
	params.Set("page", fmt.Sprintf("%d", page))
	params.Set("num_typos", numTypos)
	if len(q.FacetBy) > 0 {
		params.Set("facet_by", strings.Join(q.FacetBy, ","))
	}

	path := fmt.Sprintf("/collections/%s/documents/search?%s", url.PathEscape(t.collection), params.Encode())
	status, respBody, err := t.doRequest(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("typesense search failed (HTTP %d): %s", status, string(respBody))
	}

	var tsResp typesenseSearchResponse
	if err := json.Unmarshal(respBody, &tsResp); err != nil {
		return nil, fmt.Errorf("failed to decode typesense response: %w", err)
	}

	hits := make([]domain.SearchHit, 0, len(tsResp.Hits))
	for _, h := range tsResp.Hits {
		hl := make(map[string]string, len(h.Highlight))
		for k, v := range h.Highlight {
			if v.Snippet != "" {
				hl[k] = v.Snippet
			}
		}
		hits = append(hits, domain.SearchHit{
			Document:   h.Document,
			Score:      h.TextMatch,
			Highlights: hl,
		})
	}

	var facets map[string]map[string]int
	if len(tsResp.FacetCounts) > 0 {
		facets = make(map[string]map[string]int, len(tsResp.FacetCounts))
		for _, fc := range tsResp.FacetCounts {
			m := make(map[string]int, len(fc.Counts))
			for _, c := range fc.Counts {
				m[c.Value] = c.Count
			}
			facets[fc.FieldName] = m
		}
	}

	return &domain.SearchResult{
		Query:  q.Query,
		Engine: t.Name(),
		Total:  tsResp.Found,
		Hits:   hits,
		Facets: facets,
		TookMs: int64(tsResp.SearchTimeMs),
	}, nil
}

func (t *TypesenseSearchAdapter) Delete(ctx context.Context, ids []string) error {
	for _, id := range ids {
		clean := strings.TrimSpace(id)
		if clean == "" {
			continue
		}
		path := fmt.Sprintf("/collections/%s/documents/%s", url.PathEscape(t.collection), url.PathEscape(clean))
		status, respBody, err := t.doRequest(ctx, http.MethodDelete, path, nil, "")
		if err != nil {
			return err
		}
		if status != http.StatusOK && status != http.StatusNotFound {
			return fmt.Errorf("typesense delete failed (HTTP %d): %s", status, string(respBody))
		}
	}
	return nil
}

func (t *TypesenseSearchAdapter) Health(ctx context.Context) error {
	status, respBody, err := t.doRequest(ctx, http.MethodGet, "/health", nil, "")
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("typesense unhealthy (HTTP %d): %s", status, string(respBody))
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(respBody, &payload); err == nil {
		if ok, exists := payload["ok"].(bool); exists && !ok {
			return errors.New("typesense health returned ok=false")
		}
	}
	return nil
}
